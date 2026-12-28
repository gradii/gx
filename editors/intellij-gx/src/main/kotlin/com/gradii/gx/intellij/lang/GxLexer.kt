package com.gradii.gx.intellij.lang

import com.gradii.gx.intellij.lang.GxTokenTypes as T
import com.intellij.lexer.LexerBase
import com.intellij.psi.tree.IElementType

/**
 * Hand-written context-stack lexer for `.gx` files covering all four zones:
 *
 *  1. top-level Go header (`package`, `import`, `component` signatures with
 *     `in`/`model`/`out`/`slot` parameters and `state`),
 *  2. `<style>` blocks (selectors, `&:pseudo` states, properties, `$tokens`,
 *     hex colors, durations, numbers),
 *  3. template markup (native widgets, structural/user/named-slot tags,
 *     prefixed/event/animation attributes, `@` directives),
 *  4. balanced `{ ... }` Go expressions (keywords, types, literals, operators).
 *
 * Token classification mirrors `editors/vscode-gx/syntaxes/gx.tmLanguage.json`.
 *
 * Invariants: every call to [advance] yields a non-empty token that starts exactly
 * where the previous one ended, so the buffer range is partitioned with no gaps or
 * overlaps; unknown characters become single-character [T.BAD_CHARACTER] tokens.
 *
 * [getState] is `0` only at top level (outside any component, bracket, or pending
 * multi-token construct), which is where incremental re-highlighting restarts.
 */
class GxLexer : LexerBase() {
    private enum class Kind { TOP, HEADER, TEMPLATE, TAG_NAME, TAG_ATTRS, TAG_CLOSE, STYLE, STYLE_RULE, STYLE_VALUE, GO, DIRECTIVE }

    private enum class Dir { IF, ELSE, EMPTY, FOR, SWITCH, CASE, DEFAULT, KEY, LET }

    private class Ctx(val kind: Kind) {
        // GO: closing bracket char and token type that pop this context.
        var close: Char = '\u0000'
        var closeType: IElementType = T.RBRACE

        // GO inside `@for ( ... )`.
        var forHeader = false
        var seenOf = false

        // DIRECTIVE kind.
        var dir = Dir.IF

        // HEADER: component name seen; DIRECTIVE(LET): variable name seen.
        var nameSeen = false

        // HEADER bracket depths.
        var paren = 0
        var bracket = 0
        var brace = 0
    }

    private class Tok(val type: IElementType, val start: Int, val end: Int, val state: Int)

    private var buffer: CharSequence = ""
    private var bufStart = 0
    private var bufEnd = 0
    private var pos = 0
    private val stack = ArrayList<Ctx>()
    private val pending = ArrayDeque<Tok>()
    private var cur: Tok? = null
    private var chunkFirst = true
    private var chunkState = 0

    // Scratch result of scanGo().
    private var sType: IElementType = T.BAD_CHARACTER
    private var sEnd = 0

    override fun start(buffer: CharSequence, startOffset: Int, endOffset: Int, initialState: Int) {
        this.buffer = buffer
        bufStart = startOffset
        bufEnd = endOffset
        pos = startOffset
        stack.clear()
        stack.add(Ctx(Kind.TOP))
        pending.clear()
        cur = null
        advance()
    }

    override fun getState(): Int = cur?.state ?: 0

    override fun getTokenType(): IElementType? = cur?.type

    override fun getTokenStart(): Int = cur?.start ?: bufEnd

    override fun getTokenEnd(): Int = cur?.end ?: bufEnd

    override fun advance() {
        if (pending.isEmpty() && pos < bufEnd) lexChunk()
        cur = pending.removeFirstOrNull()
    }

    override fun getBufferSequence(): CharSequence = buffer

    override fun getBufferEnd(): Int = bufEnd

    // ------------------------------------------------------------------ driver

    private fun lexChunk() {
        chunkFirst = true
        chunkState = if (stack.size == 1 && stack[0].kind == Kind.TOP) 0 else 1
        var guard = 0
        while (pending.isEmpty() && pos < bufEnd) {
            if (stack.isEmpty()) stack.add(Ctx(Kind.TOP))
            step()
            if (pending.isEmpty() && ++guard > 64) emit(T.BAD_CHARACTER, pos + 1)
        }
    }

    private fun step() {
        val ctx = stack[stack.size - 1]
        when (ctx.kind) {
            Kind.TOP -> stepTop()
            Kind.HEADER -> stepHeader(ctx)
            Kind.TEMPLATE -> stepTemplate()
            Kind.TAG_NAME -> stepTagName()
            Kind.TAG_ATTRS -> stepTagAttrs()
            Kind.TAG_CLOSE -> stepTagClose()
            Kind.STYLE -> stepStyle()
            Kind.STYLE_RULE -> stepStyleRule()
            Kind.STYLE_VALUE -> stepStyleValue()
            Kind.GO -> stepGo(ctx)
            Kind.DIRECTIVE -> stepDirective(ctx)
        }
    }

    private fun emit(type: IElementType, end: Int) {
        val e = if (end > pos) minOf(end, bufEnd) else minOf(pos + 1, bufEnd)
        if (e <= pos) return
        val st = if (chunkFirst) chunkState else 1
        chunkFirst = false
        pending.addLast(Tok(type, pos, e, st))
        pos = e
    }

    private fun push(ctx: Ctx): Ctx {
        stack.add(ctx)
        return ctx
    }

    private fun pop() {
        if (stack.size > 1) stack.removeAt(stack.size - 1) else stack[0] = Ctx(Kind.TOP)
    }

    private fun replace(ctx: Ctx) {
        stack[stack.size - 1] = ctx
    }

    // ----------------------------------------------------------------- helpers

    private fun ch(i: Int): Char = if (i in bufStart until bufEnd) buffer[i] else '\u0000'

    private fun isWs(c: Char) = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000C'

    private fun isHWs(c: Char) = c == ' ' || c == '\t' || c == '\u000C'

    private fun isDigit(c: Char) = c in '0'..'9'

    private fun isHex(c: Char) = c in '0'..'9' || c in 'a'..'f' || c in 'A'..'F'

    private fun identStart(c: Char) = c == '_' || Character.isLetter(c)

    private fun identPart(c: Char) = c == '_' || Character.isLetterOrDigit(c)

    private fun identEnd(i: Int): Int {
        var j = i
        while (j < bufEnd && identPart(ch(j))) j++
        return j
    }

    /** `[\w-]*` continuation (CSS-like names). */
    private fun dashIdentEnd(i: Int): Int {
        var j = i
        while (j < bufEnd && (identPart(ch(j)) || ch(j) == '-')) j++
        return j
    }

    private fun skipWs(i: Int): Int {
        var j = i
        while (j < bufEnd && isWs(ch(j))) j++
        return j
    }

    private fun skipHWs(i: Int): Int {
        var j = i
        while (j < bufEnd && isHWs(ch(j))) j++
        return j
    }

    private fun lineEnd(i: Int): Int {
        var j = i
        while (j < bufEnd && ch(j) != '\n' && ch(j) != '\r') j++
        return j
    }

    private fun at(s: String, i: Int = pos): Boolean {
        if (i + s.length > bufEnd) return false
        for (k in s.indices) if (buffer[i + k] != s[k]) return false
        return true
    }

    private fun wordAt(i: Int, w: String): Boolean = at(w, i) && !identPart(ch(i + w.length))

    private fun text(s: Int, e: Int): String = buffer.subSequence(s, e).toString()

    private fun indexOf(s: String, from: Int): Int {
        var i = from
        while (i + s.length <= bufEnd) {
            if (at(s, i)) return i
            i++
        }
        return -1
    }

    private fun lexWs(horizontalOnly: Boolean): Boolean {
        var j = pos
        if (horizontalOnly) {
            while (j < bufEnd && isHWs(ch(j))) j++
        } else {
            while (j < bufEnd && isWs(ch(j))) j++
        }
        if (j == pos) return false
        emit(T.WHITE_SPACE, j)
        return true
    }

    /** `/* */`, `// ...` and `//gx:ignore GX1001, GX1002 ...` comments. */
    private fun lexComment(): Boolean {
        if (ch(pos) != '/') return false
        val n = ch(pos + 1)
        if (n == '*') {
            val idx = indexOf("*/", pos + 2)
            emit(T.BLOCK_COMMENT, if (idx < 0) bufEnd else idx + 2)
            return true
        }
        if (n != '/') return false
        val le = lineEnd(pos)
        val d = skipHWs(pos + 2)
        if (d + 9 <= le && wordAt(d, "gx:ignore")) {
            emit(T.LINE_COMMENT, d)
            emit(T.IGNORE_DIRECTIVE, d + 9)
            while (true) {
                var s = pos
                while (s < le && (isHWs(ch(s)) || ch(s) == ',')) s++
                if (s > pos && s + 6 <= le && ch(s) == 'G' && ch(s + 1) == 'X' &&
                    isDigit(ch(s + 2)) && isDigit(ch(s + 3)) && isDigit(ch(s + 4)) && isDigit(ch(s + 5))
                ) {
                    emit(T.LINE_COMMENT, s)
                    emit(T.RULE_CODE, s + 6)
                } else {
                    break
                }
            }
            if (pos < le) emit(T.LINE_COMMENT, le)
            return true
        }
        emit(T.LINE_COMMENT, le)
        return true
    }

    /** Scans a `"..."` / `'x'` literal (single line, backslash escapes). */
    private fun scanQuoted(i: Int, q: Char): Int {
        var j = i + 1
        while (j < bufEnd) {
            val c = ch(j)
            if (c == '\\') {
                j += 2
                continue
            }
            if (c == q) return j + 1
            if (c == '\n' || c == '\r') return j
            j++
        }
        return bufEnd
    }

    private fun scanRaw(i: Int): Int {
        var j = i + 1
        while (j < bufEnd && ch(j) != '`') j++
        return if (j < bufEnd) j + 1 else bufEnd
    }

    /** Emits a markup/style string literal at [pos] if present. */
    private fun lexString(): Boolean {
        when (ch(pos)) {
            '"' -> emit(T.STRING, scanQuoted(pos, '"'))
            '`' -> emit(T.RAW_STRING, scanRaw(pos))
            else -> return false
        }
        return true
    }

    /** Go numeric literal starting at [i] (digit, or `.` followed by a digit). */
    private fun scanNumber(i: Int): Int {
        var j = i
        if (ch(j) == '0' && (ch(j + 1) == 'x' || ch(j + 1) == 'X' || ch(j + 1) == 'b' || ch(j + 1) == 'B' ||
                ch(j + 1) == 'o' || ch(j + 1) == 'O')
        ) {
            j += 2
            while (j < bufEnd && (isHex(ch(j)) || ch(j) == '_')) j++
        } else {
            while (j < bufEnd && (isDigit(ch(j)) || ch(j) == '_')) j++
            if (ch(j) == '.' && ch(j + 1) != '.') {
                j++
                while (j < bufEnd && (isDigit(ch(j)) || ch(j) == '_')) j++
            }
            if ((ch(j) == 'e' || ch(j) == 'E') &&
                (isDigit(ch(j + 1)) || ((ch(j + 1) == '+' || ch(j + 1) == '-') && isDigit(ch(j + 2))))
            ) {
                j += 2
                while (j < bufEnd && isDigit(ch(j))) j++
            }
        }
        if (ch(j) == 'i') j++
        return j
    }

    /** Classifies one Go token at [pos] into [sType]/[sEnd] (never empty). */
    private fun scanGo() {
        val c = ch(pos)
        when {
            c == '"' -> set(T.STRING, scanQuoted(pos, '"'))
            c == '\'' -> set(T.STRING, scanQuoted(pos, '\''))
            c == '`' -> set(T.RAW_STRING, scanRaw(pos))
            isDigit(c) || (c == '.' && isDigit(ch(pos + 1))) -> set(T.NUMBER, scanNumber(pos))
            c == '$' && identStart(ch(pos + 1)) -> {
                val e = identEnd(pos + 1)
                set(if (text(pos + 1, e) in IMPLICIT_VARS) T.IMPLICIT_VAR else T.IDENTIFIER, e)
            }
            identStart(c) -> {
                val e = identEnd(pos)
                val w = text(pos, e)
                set(
                    when {
                        w in GO_KEYWORDS -> T.GO_KEYWORD
                        w in GO_TYPES -> T.GO_TYPE
                        w in GO_CONSTANTS -> T.GO_CONSTANT
                        ch(skipHWs(e)) == '(' -> T.FUNCTION_CALL
                        else -> T.IDENTIFIER
                    },
                    e,
                )
            }
            c == ',' -> set(T.COMMA, pos + 1)
            c == ';' -> set(T.SEMICOLON, pos + 1)
            c == ':' && ch(pos + 1) != '=' -> set(T.COLON, pos + 1)
            c == '.' && !at("...") -> set(T.DOT, pos + 1)
            else -> {
                for (op in GO_OPERATORS) {
                    if (at(op)) {
                        set(T.OPERATOR, pos + op.length)
                        return
                    }
                }
                set(T.BAD_CHARACTER, pos + 1)
            }
        }
    }

    private fun set(t: IElementType, e: Int) {
        sType = t
        sEnd = e
    }

    private fun openGo(c: Char): Ctx {
        val g = Ctx(Kind.GO)
        when (c) {
            '(' -> {
                emit(T.LPAREN, pos + 1)
                g.close = ')'
                g.closeType = T.RPAREN
            }
            '[' -> {
                emit(T.LBRACKET, pos + 1)
                g.close = ']'
                g.closeType = T.RBRACKET
            }
            else -> {
                emit(T.LBRACE, pos + 1)
                g.close = '}'
                g.closeType = T.RBRACE
            }
        }
        return push(g)
    }

    private fun openExpr(): Ctx {
        emit(T.EXPR_LBRACE, pos + 1)
        val g = Ctx(Kind.GO)
        g.close = '}'
        g.closeType = T.EXPR_RBRACE
        return push(g)
    }

    private fun plainCloser(c: Char): IElementType = when (c) {
        ')' -> T.RPAREN
        ']' -> T.RBRACKET
        else -> T.RBRACE
    }

    /** Whether a context below the top one would consume closer [c]. */
    private fun outerAccepts(c: Char): Boolean {
        for (i in stack.size - 2 downTo 0) {
            val k = stack[i]
            when (k.kind) {
                Kind.GO -> if (k.close == c) return true
                Kind.TEMPLATE, Kind.DIRECTIVE, Kind.STYLE_RULE, Kind.HEADER -> if (c == '}') return true
                Kind.TOP -> return false
                else -> {}
            }
        }
        return false
    }

    // ------------------------------------------------------- zone 1: top level

    private fun stepTop() {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        if (identStart(c)) {
            val e = identEnd(pos)
            when (text(pos, e)) {
                "component" -> {
                    emit(T.COMPONENT_KEYWORD, e)
                    push(Ctx(Kind.HEADER))
                    return
                }
                "package" -> {
                    emit(T.GO_KEYWORD, e)
                    val s = skipHWs(pos)
                    if (s > pos && identStart(ch(s))) {
                        emit(T.WHITE_SPACE, s)
                        emit(T.PACKAGE_NAME, identEnd(s))
                    }
                    return
                }
            }
        }
        if (c == '(' || c == '[' || c == '{') {
            openGo(c)
            return
        }
        if (c == ')' || c == ']' || c == '}') {
            emit(plainCloser(c), pos + 1)
            return
        }
        scanGo()
        emit(sType, sEnd)
    }

    private fun stepHeader(ctx: Ctx) {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        val zero = ctx.paren == 0 && ctx.bracket == 0 && ctx.brace == 0
        when (c) {
            '(' -> {
                ctx.paren++
                emit(T.LPAREN, pos + 1)
                return
            }
            ')' -> {
                if (ctx.paren > 0) ctx.paren--
                emit(T.RPAREN, pos + 1)
                return
            }
            '[' -> {
                ctx.bracket++
                emit(T.LBRACKET, pos + 1)
                return
            }
            ']' -> {
                if (ctx.bracket > 0) ctx.bracket--
                emit(T.RBRACKET, pos + 1)
                return
            }
            '{' -> {
                if (zero && ctx.nameSeen) {
                    emit(T.BLOCK_LBRACE, pos + 1)
                    replace(Ctx(Kind.TEMPLATE))
                } else {
                    ctx.brace++
                    emit(T.LBRACE, pos + 1)
                }
                return
            }
            '}' -> {
                if (ctx.brace > 0) {
                    ctx.brace--
                    emit(T.RBRACE, pos + 1)
                } else {
                    pop() // malformed header: let the top level consume it
                }
                return
            }
        }
        if (identStart(c)) {
            val e = identEnd(pos)
            val w = text(pos, e)
            if (zero && ctx.nameSeen && w == "state") {
                emit(T.STATE_KEYWORD, e)
                return
            }
            if (zero && !ctx.nameSeen && w != "state") {
                val n = skipWs(e)
                val nc = ch(n)
                if (nc == '[' || nc == '(' || nc == '{' || wordAt(n, "state")) {
                    emit(T.COMPONENT_NAME, e)
                    ctx.nameSeen = true
                    return
                }
            }
            if (ctx.nameSeen && ctx.paren == 1 && ctx.bracket == 0 && ctx.brace == 0 && lexParam(w, e)) return
        }
        scanGo()
        emit(sType, sEnd)
    }

    /** `in|model Name:`, `out Name(`, `slot Name` component parameters. */
    private fun lexParam(w: String, e: Int): Boolean {
        if (w != "in" && w != "model" && w != "out" && w != "slot") return false
        val s = skipWs(e)
        if (s == e || !identStart(ch(s))) return false
        val ne = identEnd(s)
        val after = ch(skipWs(ne))
        val nameType = when (w) {
            "in", "model" -> if (after == ':') T.PARAM_NAME else return false
            "out" -> if (after == '(') T.EVENT_NAME else return false
            else -> T.SLOT_NAME
        }
        emit(T.PARAM_MODIFIER, e)
        emit(T.WHITE_SPACE, s)
        emit(nameType, ne)
        return true
    }

    // --------------------------------------------------------- zone 3: markup

    private fun stepTemplate() {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        when {
            c == '<' -> {
                if (at("<style") && !identPart(ch(pos + 6))) {
                    val g = skipHWs(pos + 6)
                    if (ch(g) == '>') {
                        val nameEnd = pos + 6
                        emit(T.TAG_START, pos + 1)
                        emit(T.STYLE_TAG_NAME, nameEnd)
                        if (g > pos) emit(T.WHITE_SPACE, g)
                        emit(T.TAG_END, g + 1)
                        push(Ctx(Kind.STYLE))
                        return
                    }
                }
                val n = ch(pos + 1)
                when {
                    n == '/' -> {
                        emit(T.TAG_END_OPEN, pos + 2)
                        push(Ctx(Kind.TAG_CLOSE))
                    }
                    identStart(n) || n == ':' -> {
                        emit(T.TAG_START, pos + 1)
                        push(Ctx(Kind.TAG_NAME))
                    }
                    else -> emit(T.TEXT, pos + 1)
                }
            }
            c == '@' && identStart(ch(pos + 1)) -> {
                val e = identEnd(pos + 1)
                val dir = DIRECTIVES[text(pos + 1, e)]
                if (dir == null) {
                    emit(T.TEXT, e)
                    return
                }
                emit(T.DIRECTIVE, e)
                var d = dir
                if (d == Dir.ELSE) {
                    val s = skipHWs(pos)
                    if (s > pos && wordAt(s, "if")) {
                        emit(T.WHITE_SPACE, s)
                        emit(T.DIRECTIVE, s + 2)
                        d = Dir.IF
                    }
                }
                push(Ctx(Kind.DIRECTIVE)).dir = d
            }
            c == '{' -> openExpr()
            c == '}' -> {
                emit(T.BLOCK_RBRACE, pos + 1)
                pop()
            }
            else -> {
                var j = pos
                while (j < bufEnd) {
                    val k = ch(j)
                    if (isWs(k) || k == '<' || k == '{' || k == '}' || k == '@') break
                    if (k == '/' && (ch(j + 1) == '/' || ch(j + 1) == '*')) break
                    j++
                }
                emit(T.TEXT, if (j > pos) j else pos + 1)
            }
        }
    }

    /** Tag name after `<` / `</`: `Widget`, `ns.Component`, `slot`, `style`. */
    private fun lexTagName() {
        val segEnds = ArrayList<Int>(2)
        var e = identEnd(pos)
        segEnds.add(e)
        while (ch(e) == '.' && identStart(ch(e + 1))) {
            e = identEnd(e + 1)
            segEnds.add(e)
        }
        if (segEnds.size == 1) {
            emit(classifyTag(text(pos, e)), e)
            return
        }
        for (i in 0 until segEnds.size - 1) {
            emit(T.TAG_NAMESPACE, segEnds[i])
            emit(T.DOT, segEnds[i] + 1)
        }
        emit(T.COMPONENT_TAG, segEnds.last())
    }

    private fun classifyTag(name: String): IElementType = when {
        name == "style" -> T.STYLE_TAG_NAME
        name in WIDGET_TAGS -> T.WIDGET_TAG
        name in STRUCTURAL_TAGS -> T.STRUCTURAL_TAG
        else -> T.COMPONENT_TAG
    }

    private fun stepTagName() {
        val c = ch(pos)
        if (c == ':' && identStart(ch(pos + 1))) {
            emit(T.COLON, pos + 1)
            emit(T.SLOT_TAG_NAME, identEnd(pos))
        } else if (identStart(c)) {
            lexTagName()
        }
        replace(Ctx(Kind.TAG_ATTRS))
    }

    private fun stepTagAttrs() {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        when {
            c == '/' && ch(pos + 1) == '>' -> {
                emit(T.TAG_SELF_CLOSE, pos + 2)
                pop()
            }
            c == '>' -> {
                emit(T.TAG_END, pos + 1)
                pop()
            }
            c == '[' -> openGo(c)
            c == '{' -> openExpr()
            c == '"' || c == '`' -> lexString()
            c == '=' -> {
                emit(T.EQ, pos + 1)
                val s = skipHWs(pos)
                val v = ch(s)
                if (s < bufEnd && !isWs(v) && v != '"' && v != '`' && v != '{' && v != '/' && v != '>') {
                    var j = s
                    while (j < bufEnd && !isWs(ch(j)) && ch(j) != '>' && !(ch(j) == '/' && ch(j + 1) == '>')) j++
                    if (s > pos) emit(T.WHITE_SPACE, s)
                    emit(classifyAttrValue(text(s, j)), j)
                }
            }
            c == '@' && identStart(ch(pos + 1)) -> {
                val e = identEnd(pos + 1)
                val w = text(pos + 1, e)
                if (w == "transition" || w == "tween") {
                    emit(T.ANIMATION_ATTR, e)
                    if (ch(pos) == ':' && identStart(ch(pos + 1))) {
                        emit(T.COLON, pos + 1)
                        emit(T.ATTR_NAME, dashIdentEnd(pos))
                    }
                } else {
                    emit(T.EVENT_ATTR, e)
                }
            }
            identStart(c) -> {
                val e = identEnd(pos)
                val w = text(pos, e)
                if (ch(e) == ':' && identStart(ch(e + 1))) {
                    if (w == "let") {
                        emit(T.ATTR_PREFIX, e)
                        emit(T.COLON, e + 1)
                        emit(T.LOCAL_VAR, identEnd(pos))
                        return
                    }
                    if (w == "model" || w == "class" || w == "raw") {
                        emit(T.ATTR_PREFIX, e)
                        emit(T.COLON, e + 1)
                        emit(T.ATTR_NAME, dashIdentEnd(pos))
                        return
                    }
                }
                val de = dashIdentEnd(pos)
                emit(if (w == "ref" && de == e) T.ATTR_REF else T.ATTR_NAME, de)
            }
            c == '<' || c == '}' -> pop() // unterminated tag: let the template recover
            else -> emit(T.BAD_CHARACTER, pos + 1)
        }
    }

    private fun classifyAttrValue(v: String): IElementType = when {
        DURATION_RE.matches(v) -> T.DURATION
        NUMBER_RE.matches(v) -> T.NUMBER
        v == "true" || v == "false" -> T.BOOLEAN
        else -> T.ATTR_VALUE
    }

    private fun stepTagClose() {
        if (lexWs(false)) return
        val c = ch(pos)
        when {
            c == '>' -> {
                emit(T.TAG_END, pos + 1)
                pop()
            }
            c == ':' && identStart(ch(pos + 1)) -> {
                emit(T.COLON, pos + 1)
                emit(T.SLOT_TAG_NAME, identEnd(pos))
            }
            identStart(c) -> lexTagName()
            else -> pop()
        }
    }

    // ---------------------------------------------------------- zone 2: style

    /** `</style>` closing the style block (only valid in the STYLE context). */
    private fun lexStyleEnd(): Boolean {
        if (!at("</style") || identPart(ch(pos + 7))) return false
        emit(T.TAG_END_OPEN, pos + 2)
        emit(T.STYLE_TAG_NAME, pos + 5)
        val g = skipHWs(pos)
        if (ch(g) == '>') {
            if (g > pos) emit(T.WHITE_SPACE, g)
            emit(T.TAG_END, g + 1)
        }
        pop()
        return true
    }

    private fun lexSelector(): Boolean {
        if (ch(pos) != '.') return false
        val n = if (ch(pos + 1) == '-') pos + 2 else pos + 1
        if (!identStart(ch(n))) return false
        emit(T.STYLE_SELECTOR, dashIdentEnd(n))
        return true
    }

    private fun lexNesting(): Boolean {
        if (ch(pos) != '&') return false
        emit(T.STYLE_NESTING, pos + 1)
        if (ch(pos) == ':' && identStart(ch(pos + 1))) {
            emit(T.COLON, pos + 1)
            emit(T.STYLE_PSEUDO, dashIdentEnd(pos))
        }
        return true
    }

    private fun stepStyle() {
        if (lexWs(false) || lexComment() || lexStyleEnd() || lexSelector() || lexNesting()) return
        val c = ch(pos)
        when {
            c == '<' || c == '}' -> pop() // missing `</style>`: recover in the template
            c == '{' -> {
                emit(T.LBRACE, pos + 1)
                push(Ctx(Kind.STYLE_RULE))
            }
            identStart(c) -> emit(T.IDENTIFIER, dashIdentEnd(pos))
            c == ',' -> emit(T.COMMA, pos + 1)
            else -> emit(T.BAD_CHARACTER, pos + 1)
        }
    }

    private fun stepStyleRule() {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        if (c == '<') {
            pop()
            return
        }
        if (lexSelector() || lexNesting()) return
        when {
            c == '}' -> {
                emit(T.RBRACE, pos + 1)
                pop()
            }
            c == '{' -> {
                emit(T.LBRACE, pos + 1)
                push(Ctx(Kind.STYLE_RULE))
            }
            c == ';' -> emit(T.SEMICOLON, pos + 1)
            c == ',' -> emit(T.COMMA, pos + 1)
            identStart(c) || (c == '-' && identStart(ch(pos + 1))) -> {
                val e = dashIdentEnd(pos)
                val k = skipHWs(e)
                if (ch(k) == ':') {
                    emit(if (text(pos, e) in STYLE_PROPERTIES) T.STYLE_PROPERTY else T.STYLE_PROPERTY_CUSTOM, e)
                    if (k > pos) emit(T.WHITE_SPACE, k)
                    emit(T.COLON, k + 1)
                    push(Ctx(Kind.STYLE_VALUE))
                } else {
                    emit(T.IDENTIFIER, e)
                }
            }
            else -> emit(T.BAD_CHARACTER, pos + 1)
        }
    }

    private fun stepStyleValue() {
        val c = ch(pos)
        if (c == '\n' || c == '\r') {
            pop()
            return
        }
        if (lexWs(true) || lexComment() || lexString()) return
        when {
            c == ';' -> {
                emit(T.SEMICOLON, pos + 1)
                pop()
            }
            c == '}' || c == '<' -> pop()
            c == '$' && identStart(ch(pos + 1)) -> {
                var j = pos + 1
                while (j < bufEnd && (identPart(ch(j)) || ch(j) == '.' || ch(j) == '-')) j++
                emit(T.DESIGN_TOKEN, j)
            }
            c == '#' -> {
                var j = pos + 1
                while (j < bufEnd && isHex(ch(j))) j++
                val n = j - pos - 1
                if ((n == 3 || n == 4 || n == 6 || n == 8) && !identPart(ch(j))) {
                    emit(T.HEX_COLOR, j)
                } else {
                    val k = identEnd(pos + 1)
                    emit(if (k > pos + 1) T.INVALID_COLOR else T.BAD_CHARACTER, k)
                }
            }
            isDigit(c) || ((c == '-' || c == '.') && isDigit(ch(pos + 1))) -> {
                var j = if (c == '-') pos + 1 else pos
                while (j < bufEnd && isDigit(ch(j))) j++
                if (ch(j) == '.' && isDigit(ch(j + 1))) {
                    j++
                    while (j < bufEnd && isDigit(ch(j))) j++
                }
                when {
                    c != '-' && at("ms", j) && !identPart(ch(j + 2)) -> emit(T.DURATION, j + 2)
                    c != '-' && ch(j) == 's' && !identPart(ch(j + 1)) -> emit(T.DURATION, j + 1)
                    else -> emit(T.NUMBER, j)
                }
            }
            identStart(c) -> {
                val e = dashIdentEnd(pos)
                val w = text(pos, e)
                emit(
                    when {
                        w == "true" || w == "false" -> T.BOOLEAN
                        w in STYLE_VALUE_KEYWORDS -> T.STYLE_VALUE_KEYWORD
                        else -> T.IDENTIFIER
                    },
                    e,
                )
            }
            c == ',' -> emit(T.COMMA, pos + 1)
            c == '(' -> emit(T.LPAREN, pos + 1)
            c == ')' -> emit(T.RPAREN, pos + 1)
            c == '/' || c == '%' || c == '*' || c == '+' || c == '-' -> emit(T.OPERATOR, pos + 1)
            else -> emit(T.BAD_CHARACTER, pos + 1)
        }
    }

    // ------------------------------------------------- zone 4: Go expressions

    private fun stepGo(ctx: Ctx) {
        if (lexWs(false) || lexComment()) return
        val c = ch(pos)
        if (c == '(' || c == '[' || c == '{') {
            openGo(c)
            return
        }
        if (c == ')' || c == ']' || c == '}') {
            when {
                c == ctx.close -> {
                    emit(ctx.closeType, pos + 1)
                    pop()
                }
                outerAccepts(c) -> pop()
                else -> emit(plainCloser(c), pos + 1)
            }
            return
        }
        scanGo()
        var t = sType
        if (ctx.forHeader && (t == T.IDENTIFIER || t == T.FUNCTION_CALL)) {
            when (text(pos, sEnd)) {
                "of" -> {
                    t = T.DIRECTIVE_KEYWORD
                    ctx.seenOf = true
                }
                "track" -> t = T.DIRECTIVE_KEYWORD
                else -> if (!ctx.seenOf) t = T.LOCAL_VAR
            }
        }
        emit(t, sEnd)
    }

    /** Header of an `@` directive up to its `{` block, `:` (case/default) or end of line (`@let`). */
    private fun stepDirective(ctx: Ctx) {
        val c = ch(pos)
        if (ctx.dir == Dir.LET) {
            if (c == '\n' || c == '\r') {
                pop()
                return
            }
            if (lexWs(true) || lexComment()) return
            if (c == '(' || c == '[' || c == '{') {
                openGo(c)
                return
            }
            if (c == ')' || c == ']' || c == '}') {
                if (outerAccepts(c)) pop() else emit(plainCloser(c), pos + 1)
                return
            }
            scanGo()
            var t = sType
            if (!ctx.nameSeen && (t == T.IDENTIFIER || t == T.FUNCTION_CALL)) {
                t = T.LOCAL_VAR
                ctx.nameSeen = true
            }
            emit(t, sEnd)
            return
        }
        if (lexWs(false) || lexComment()) return
        if (c == '{') {
            emit(T.BLOCK_LBRACE, pos + 1)
            replace(Ctx(Kind.TEMPLATE))
            return
        }
        if ((ctx.dir == Dir.CASE || ctx.dir == Dir.DEFAULT) && c == ':' && ch(pos + 1) != '=') {
            emit(T.COLON, pos + 1)
            pop()
            return
        }
        if (ctx.dir == Dir.ELSE || ctx.dir == Dir.EMPTY || ctx.dir == Dir.DEFAULT) {
            pop() // no expression expected: back to markup
            return
        }
        if (c == '(' || c == '[') {
            val g = openGo(c)
            if (ctx.dir == Dir.FOR && c == '(') g.forHeader = true
            return
        }
        if (c == ')' || c == ']' || c == '}') {
            if (outerAccepts(c)) pop() else emit(plainCloser(c), pos + 1)
            return
        }
        scanGo()
        emit(sType, sEnd)
    }

    companion object {
        private val DIRECTIVES = mapOf(
            "if" to Dir.IF, "show" to Dir.IF, "else" to Dir.ELSE, "empty" to Dir.EMPTY, "for" to Dir.FOR,
            "switch" to Dir.SWITCH, "case" to Dir.CASE, "default" to Dir.DEFAULT,
            "key" to Dir.KEY, "let" to Dir.LET,
        )

        /** Native Catalog widgets (`compiler/catalog.go` DefaultCatalog, tmLanguage `tag-native`). */
        @JvmField
        val WIDGET_TAGS: Set<String> = setOf(
            "TextureProgressBar", "NinePatchRect", "TextureButton", "OptionButton", "TabContainer",
            "AspectRatio", "CheckButton", "ProgressBar", "TextureRect", "HSeparator", "LinkButton",
            "VSeparator", "ColorRect", "CheckBox", "Foldable", "ItemList", "LineEdit", "RichText",
            "TextEdit", "Control", "HSlider", "SpinBox", "VSlider", "Button", "Center", "HSplit",
            "Margin", "Scroll", "TabBar", "VSplit", "Label", "Panel", "Flow", "Grid", "HBox", "Tree", "VBox",
        )

        @JvmField
        val STRUCTURAL_TAGS: Set<String> = setOf("PortalTemplate", "PortalOutlet", "Portal", "slot")

        /** Built-in `<style>` property keys (tmLanguage `style-property` + `compiler/style_parser.go`). */
        @JvmField
        val STYLE_PROPERTIES: Set<String> = setOf(
            "border-color", "background", "font-color", "font-size", "padding-x", "padding-y", "min-size",
            "padding", "border", "expand", "radius", "shadow", "color", "bold", "gap", "bg",
            "nine-slice", "nine-slice-center", "nine-slice-stretch", "nine-slice-tint", "tint",
        )

        private val STYLE_VALUE_KEYWORDS = setOf(
            "h", "v", "both", "hv", "all", "horizontal", "vertical",
            "none", "auto", "fill", "shrink", "center", "begin", "end",
            "stretch", "tile", "tile-fit",
        )

        private val IMPLICIT_VARS = setOf("event", "index", "count", "first", "last", "even", "odd")

        private val GO_KEYWORDS = setOf(
            "break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough",
            "for", "func", "go", "goto", "if", "import", "interface", "map", "package", "range",
            "return", "select", "struct", "switch", "type", "var",
        )

        private val GO_TYPES = setOf(
            "bool", "byte", "complex64", "complex128", "error", "float32", "float64", "int", "int8",
            "int16", "int32", "int64", "rune", "string", "uint", "uint8", "uint16", "uint32", "uint64",
            "uintptr", "any", "comparable",
        )

        private val GO_CONSTANTS = setOf("true", "false", "nil", "iota")

        private val GO_OPERATORS = listOf(
            "<<=", ">>=", "&^=", "...", "&&", "||", "<-", "++", "--", "==", "!=", "<=", ">=", ":=",
            "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "&^",
            "+", "-", "*", "/", "%", "&", "|", "^", "<", ">", "=", "!", "~",
        )

        private val DURATION_RE = Regex("""\d+(?:\.\d+)?(?:ms|s)""")
        private val NUMBER_RE = Regex("""-?\d+(?:\.\d+)?""")
    }
}
