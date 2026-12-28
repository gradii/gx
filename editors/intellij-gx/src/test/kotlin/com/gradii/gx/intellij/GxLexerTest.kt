package com.gradii.gx.intellij

import com.gradii.gx.intellij.lang.GxLexer
import com.gradii.gx.intellij.lang.GxTokenTypes
import com.intellij.psi.tree.IElementType
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.File

/**
 * Verifies [GxLexer] on the VS Code grammar fixture and on every real `.gx` file in
 * the repository: 100% contiguous coverage, no BAD_CHARACTER tokens, balanced
 * contexts at EOF, restartability from every state-0 token, and expected
 * four-zone token classification on `sample.gx`.
 */
class GxLexerTest {
    private data class Tok(val type: IElementType, val start: Int, val end: Int, val state: Int, val text: String)

    private val repoRoot: File = File(System.getProperty("gx.repoRoot") ?: "../..").canonicalFile

    private fun lex(text: CharSequence, start: Int = 0, end: Int = text.length): List<Tok> {
        val lexer = GxLexer()
        lexer.start(text, start, end, 0)
        val out = ArrayList<Tok>()
        var guard = 0
        while (lexer.tokenType != null) {
            val t = lexer.tokenType!!
            out.add(Tok(t, lexer.tokenStart, lexer.tokenEnd, lexer.state, text.subSequence(lexer.tokenStart, lexer.tokenEnd).toString()))
            lexer.advance()
            if (++guard > text.length + 10) fail("lexer did not terminate")
        }
        return out
    }

    private fun assertCoverage(name: String, text: String, toks: List<Tok>) {
        var expected = 0
        for (t in toks) {
            if (t.start != expected) fail("$name: gap/overlap at offset $expected (next token ${t.type} starts at ${t.start})")
            if (t.end <= t.start) fail("$name: empty token ${t.type} at ${t.start}")
            expected = t.end
        }
        assertEquals("$name: tokens must cover the whole buffer", text.length, expected)
    }

    private fun lineOf(text: String, offset: Int): Int = text.substring(0, offset).count { it == '\n' } + 1

    private fun checkFile(file: File) {
        val text = file.readText()
        val toks = lex(text)
        assertCoverage(file.path, text, toks)
        val bad = toks.filter { it.type == GxTokenTypes.BAD_CHARACTER }
        if (bad.isNotEmpty()) {
            fail("${file.path}: BAD_CHARACTER tokens: " + bad.take(5).joinToString { "'${it.text}'@line ${lineOf(text, it.start)}" })
        }
        // The real corpus has no free text or malformed colors: TEXT/INVALID_COLOR
        // there would mean some construct is not recognized.
        val unrecognized = toks.filter { it.type == GxTokenTypes.TEXT || it.type == GxTokenTypes.INVALID_COLOR }
        if (unrecognized.isNotEmpty()) {
            fail("${file.path}: unrecognized tokens: " + unrecognized.take(5).joinToString { "${it.type}'${it.text}'@line ${lineOf(text, it.start)}" })
        }
        // Every file must end back at top level: the last component body closed.
        val lastCode = toks.lastOrNull { it.type != GxTokenTypes.WHITE_SPACE && it.type !in GxTokenTypes.COMMENTS }
        assertTrue("${file.path}: last code token should close a component block, got ${lastCode?.type}", lastCode == null || lastCode.type == GxTokenTypes.BLOCK_RBRACE)
        assertEquals("${file.path}: trailing whitespace should be at top level (state 0)", 0, toks.last().state)

        // Incremental highlighting restarts at state-0 tokens: re-lexing from there
        // must reproduce exactly the same token stream.
        for ((i, t) in toks.withIndex()) {
            if (t.state != 0) continue
            val again = lex(text, t.start, text.length)
            val expected = toks.subList(i, toks.size).map { Triple(it.type, it.start, it.end) }
            val actual = again.map { Triple(it.type, it.start, it.end) }
            if (expected != actual) fail("${file.path}: restart at offset ${t.start} (line ${lineOf(text, t.start)}) diverges")
        }
    }

    private fun repoGxFiles(): List<File> {
        val dirs = listOf("tkit", "examples/gallery", "gxtest").map { File(repoRoot, it) }
        return dirs.filter { it.isDirectory }
            .flatMap { d -> d.walkTopDown().filter { it.isFile && it.extension == "gx" }.toList() }
            .sortedBy { it.path }
    }

    @Test
    fun coversAllRepositoryGxFiles() {
        val files = repoGxFiles()
        assertTrue("expected the repository .gx corpus under $repoRoot (found ${files.size})", files.size >= 31)
        for (f in files) checkFile(f)
    }

    @Test
    fun coversSampleFixture() {
        checkFile(sampleFile())
    }

    private fun sampleFile(): File {
        val f = File(repoRoot, "editors/vscode-gx/test/testdata/sample.gx")
        assertTrue("missing ${f.path}", f.isFile)
        return f
    }

    @Test
    fun classifiesFourZonesInSample() {
        val text = sampleFile().readText()
        val toks = lex(text)
        val T = GxTokenTypes

        fun has(tokenText: String, type: IElementType) {
            assertTrue("expected '$tokenText' as $type; got ${toks.filter { it.text == tokenText }.map { it.type }.distinct()}",
                toks.any { it.text == tokenText && it.type == type })
        }

        fun never(tokenText: String, type: IElementType) {
            assertTrue("'$tokenText' must not lex as $type", toks.none { it.text == tokenText && it.type == type })
        }

        // Zone 1: header.
        has("package", T.GO_KEYWORD)
        has("hud", T.PACKAGE_NAME)
        has("import", T.GO_KEYWORD)
        has("\"fmt\"", T.STRING)
        has("// meter_card.gx — grammar fixture covering all four zones.", T.LINE_COMMENT)
        has("/* MeterCard renders a reactor gauge.\n   Block comments span lines. */", T.BLOCK_COMMENT)
        has("component", T.COMPONENT_KEYWORD)
        has("MeterCard", T.COMPONENT_NAME)
        has("Small", T.COMPONENT_NAME)
        has("in", T.PARAM_MODIFIER)
        has("model", T.PARAM_MODIFIER)
        has("out", T.PARAM_MODIFIER)
        has("slot", T.PARAM_MODIFIER)
        has("Title", T.PARAM_NAME)
        has("Level", T.PARAM_NAME)
        has("Triggered", T.EVENT_NAME)
        has("Closed", T.EVENT_NAME)
        has("Footer", T.SLOT_NAME)
        has("state", T.STATE_KEYWORD)
        has("float64", T.GO_TYPE)
        has("any", T.GO_TYPE)
        has("50.0", T.NUMBER)
        has("gx:ignore", T.IGNORE_DIRECTIVE)
        has("GX1002", T.RULE_CODE)

        // Zone 2: <style>.
        has("style", T.STYLE_TAG_NAME)
        has(".card", T.STYLE_SELECTOR)
        has(".danger", T.STYLE_SELECTOR)
        has("&", T.STYLE_NESTING)
        has("hover", T.STYLE_PSEUDO)
        has("pressed", T.STYLE_PSEUDO)
        has("padding", T.STYLE_PROPERTY)
        has("border-color", T.STYLE_PROPERTY)
        has("font-size", T.STYLE_PROPERTY)
        has("min-size", T.STYLE_PROPERTY)
        has("\$surface.card", T.DESIGN_TOKEN)
        has("\$border.default", T.DESIGN_TOKEN)
        has("\$danger", T.DESIGN_TOKEN)
        has("#00000080", T.HEX_COLOR)
        has("#1E2230", T.HEX_COLOR)
        has("12", T.NUMBER)
        has("true", T.BOOLEAN)
        has("// style comment", T.LINE_COMMENT)

        // Zone 3: markup.
        has("@let", T.DIRECTIVE)
        has("isDanger", T.LOCAL_VAR)
        has("@if", T.DIRECTIVE)
        has("@else", T.DIRECTIVE)
        has("if", T.DIRECTIVE)
        has("@for", T.DIRECTIVE)
        has("@empty", T.DIRECTIVE)
        has("@switch", T.DIRECTIVE)
        has("@case", T.DIRECTIVE)
        has("@default", T.DIRECTIVE)
        has("@key", T.DIRECTIVE)
        has("of", T.DIRECTIVE_KEYWORD)
        has("track", T.DIRECTIVE_KEYWORD)
        has("item", T.LOCAL_VAR)
        has("Panel", T.WIDGET_TAG)
        has("VBox", T.WIDGET_TAG)
        has("ProgressBar", T.WIDGET_TAG)
        has("HSlider", T.WIDGET_TAG)
        has("ColorRect", T.WIDGET_TAG)
        has("Portal", T.STRUCTURAL_TAG)
        has("PortalTemplate", T.STRUCTURAL_TAG)
        has("PortalOutlet", T.STRUCTURAL_TAG)
        has("slot", T.STRUCTURAL_TAG)
        has("StatCard", T.COMPONENT_TAG)
        has("tk", T.TAG_NAMESPACE)
        has("TTabs", T.COMPONENT_TAG)
        has("TButton", T.COMPONENT_TAG)
        has("Bar", T.SLOT_TAG_NAME)
        has("<", T.TAG_START)
        has("</", T.TAG_END_OPEN)
        has(">", T.TAG_END)
        has("/>", T.TAG_SELF_CLOSE)
        has("class", T.ATTR_PREFIX)
        has("model", T.ATTR_PREFIX)
        has("raw", T.ATTR_PREFIX)
        has("let", T.ATTR_PREFIX)
        has("ctx", T.LOCAL_VAR)
        has("ref", T.ATTR_REF)
        has("@Click", T.EVENT_ATTR)
        has("@KeyDown", T.EVENT_ATTR)
        has("@tween", T.ANIMATION_ATTR)
        has("@transition", T.ANIMATION_ATTR)
        has("fade", T.ATTR_NAME)
        has("expand", T.ATTR_NAME)
        has("140ms", T.DURATION)
        has("8", T.NUMBER)
        has("\"180ms cubic out\"", T.STRING)
        has("\$event", T.IMPLICIT_VAR)
        has("\$index", T.IMPLICIT_VAR)
        has("\$first", T.IMPLICIT_VAR)
        has("{", T.BLOCK_LBRACE)
        has("}", T.BLOCK_RBRACE)
        has("{", T.EXPR_LBRACE)
        has("}", T.EXPR_RBRACE)

        // Zone 4: Go expressions.
        has("func", T.GO_KEYWORD)
        has("map", T.GO_KEYWORD)
        has("int", T.GO_TYPE)
        has("string", T.GO_TYPE)
        has("nil", T.GO_CONSTANT)
        has("Sprintf", T.FUNCTION_CALL)
        has("\"%s: %.0f%%\"", T.STRING)
        has(">=", T.OPERATOR)
        has("||", T.OPERATOR)
        has("85.0", T.NUMBER)
        has("{", T.LBRACE)
        has("}", T.RBRACE)

        never("hover", T.IDENTIFIER)
        never("Panel", T.COMPONENT_TAG)
        never("StatCard", T.WIDGET_TAG)
    }

    @Test
    fun partitionsArbitraryAndBrokenInput() {
        val inputs = listOf(
            "",
            "component",
            "component X(",
            "component X() { <Label text={u.foo( /> <",
            "component X() { <style> .a { bg: #12; color: \$x.y; } ",
            "component X() { @if a { @for (x of y; track x) { <:S let:v> } } } } } )))",
            "\u0000@#\\'\"`/*",
            "package p\ncomponent A() state {\n\t@let f = func() {\n\t}\n\t<HBox />\n}\n",
        )
        for (s in inputs) {
            val toks = lex(s)
            assertCoverage("input <$s>", s, toks)
            // Also lex every suffix to exercise mid-buffer starts.
            for (start in s.indices) assertCoverage("suffix of <$s> at $start", s.substring(start), lex(s.substring(start)))
        }
    }

    @Test
    fun partitionsSubRanges() {
        val text = sampleFile().readText()
        val start = text.indexOf("<style>")
        val end = text.indexOf("</style>") + 8
        val toks = lex(text, start, end)
        var expected = start
        for (t in toks) {
            assertEquals(expected, t.start)
            expected = t.end
        }
        assertEquals(end, expected)
    }

    @Test
    fun lexesShowDirective() {
        val src = "package p\ncomponent (u *P) P(in Open: bool = true, in Alt: bool = false) {\n\t@show u.Open.Get() {\n\t\t<Label text=\"ok\" />\n\t} @else if u.Alt.Get() {\n\t\t<Label text=\"alt\" />\n\t} @else {\n\t\t<Label text=\"off\" />\n\t}\n\t@showcase\n}\n"
        val toks = lex(src)
        assertCoverage("show directive", src, toks)
        assertTrue(toks.any { it.text == "@show" && it.type == GxTokenTypes.DIRECTIVE })
        assertTrue(toks.any { it.text == "Label" && it.type == GxTokenTypes.WIDGET_TAG })
        assertTrue(toks.any { it.text == "@else" && it.type == GxTokenTypes.DIRECTIVE })
        assertTrue(toks.any { it.text == "if" && it.type == GxTokenTypes.DIRECTIVE })
        assertTrue(toks.none { it.text == "@showcase" && it.type == GxTokenTypes.DIRECTIVE })
    }
}
