package com.gradii.gx.intellij.lang

import com.intellij.psi.TokenType
import com.intellij.psi.tree.IElementType
import com.intellij.psi.tree.TokenSet

/** A lexer token of the `.gx` language. */
class GxTokenType(debugName: String) : IElementType(debugName, GxLanguage) {
    override fun toString(): String = "GxTokenType." + super.toString()
}

/**
 * Token types produced by [GxLexer] across the four `.gx` zones. Names mirror the
 * TextMate scopes in `editors/vscode-gx/syntaxes/gx.tmLanguage.json`.
 */
object GxTokenTypes {
    @JvmField val WHITE_SPACE: IElementType = TokenType.WHITE_SPACE
    @JvmField val BAD_CHARACTER: IElementType = TokenType.BAD_CHARACTER

    // ---- shared: comments, literals, punctuation ----
    /** `// ...` (comment.line.double-slash). */
    @JvmField val LINE_COMMENT = GxTokenType("LINE_COMMENT")
    /** `/* ... */` (comment.block). */
    @JvmField val BLOCK_COMMENT = GxTokenType("BLOCK_COMMENT")
    /** `gx:ignore` in `//gx:ignore GX1002` (keyword.other.directive.ignore). */
    @JvmField val IGNORE_DIRECTIVE = GxTokenType("IGNORE_DIRECTIVE")
    /** `GX1002` after `//gx:ignore` (constant.other.rule-code). */
    @JvmField val RULE_CODE = GxTokenType("RULE_CODE")
    /** `"..."` or `'x'` (string.quoted.double). */
    @JvmField val STRING = GxTokenType("STRING")
    /** `` `...` `` (string.quoted.raw). */
    @JvmField val RAW_STRING = GxTokenType("RAW_STRING")
    /** Numeric literal (constant.numeric). */
    @JvmField val NUMBER = GxTokenType("NUMBER")
    /** `180ms`, `0.2s` (constant.numeric.duration). */
    @JvmField val DURATION = GxTokenType("DURATION")
    /** `true` / `false` outside Go expressions (constant.language.boolean). */
    @JvmField val BOOLEAN = GxTokenType("BOOLEAN")
    @JvmField val IDENTIFIER = GxTokenType("IDENTIFIER")
    @JvmField val OPERATOR = GxTokenType("OPERATOR")
    @JvmField val EQ = GxTokenType("EQ")
    @JvmField val LPAREN = GxTokenType("LPAREN")
    @JvmField val RPAREN = GxTokenType("RPAREN")
    @JvmField val LBRACKET = GxTokenType("LBRACKET")
    @JvmField val RBRACKET = GxTokenType("RBRACKET")
    /** Go composite / func-literal braces and `<style>` rule braces. */
    @JvmField val LBRACE = GxTokenType("LBRACE")
    @JvmField val RBRACE = GxTokenType("RBRACE")
    /** Component body and directive block braces (punctuation.section.template / block). */
    @JvmField val BLOCK_LBRACE = GxTokenType("BLOCK_LBRACE")
    @JvmField val BLOCK_RBRACE = GxTokenType("BLOCK_RBRACE")
    /** Embedded Go expression delimiters `{ ... }` in markup (punctuation.section.embedded). */
    @JvmField val EXPR_LBRACE = GxTokenType("EXPR_LBRACE")
    @JvmField val EXPR_RBRACE = GxTokenType("EXPR_RBRACE")
    @JvmField val COMMA = GxTokenType("COMMA")
    @JvmField val DOT = GxTokenType("DOT")
    @JvmField val COLON = GxTokenType("COLON")
    @JvmField val SEMICOLON = GxTokenType("SEMICOLON")

    // ---- zone 1: top-level Go header ----
    /** `component` (storage.type.component). */
    @JvmField val COMPONENT_KEYWORD = GxTokenType("COMPONENT_KEYWORD")
    /** Component declaration name (entity.name.function.component). */
    @JvmField val COMPONENT_NAME = GxTokenType("COMPONENT_NAME")
    /** `package` name (entity.name.type.package). */
    @JvmField val PACKAGE_NAME = GxTokenType("PACKAGE_NAME")
    /** `in` / `model` / `out` / `slot` (storage.modifier.parameter). */
    @JvmField val PARAM_MODIFIER = GxTokenType("PARAM_MODIFIER")
    /** `in`/`model` parameter name (variable.parameter). */
    @JvmField val PARAM_NAME = GxTokenType("PARAM_NAME")
    /** `out` event name (entity.name.function.event). */
    @JvmField val EVENT_NAME = GxTokenType("EVENT_NAME")
    /** `slot` parameter name (entity.name.tag.slot). */
    @JvmField val SLOT_NAME = GxTokenType("SLOT_NAME")
    /** `state` (storage.modifier.state). */
    @JvmField val STATE_KEYWORD = GxTokenType("STATE_KEYWORD")

    // ---- zone 2: <style> ----
    /** `style` in `<style>` / `</style>` (entity.name.tag.style). */
    @JvmField val STYLE_TAG_NAME = GxTokenType("STYLE_TAG_NAME")
    /** `.card` (entity.other.attribute-name.class.css). */
    @JvmField val STYLE_SELECTOR = GxTokenType("STYLE_SELECTOR")
    /** `&` (entity.name.tag.nesting.css). */
    @JvmField val STYLE_NESTING = GxTokenType("STYLE_NESTING")
    /** `hover` in `&:hover` (entity.other.attribute-name.pseudo-class.css). */
    @JvmField val STYLE_PSEUDO = GxTokenType("STYLE_PSEUDO")
    /** Built-in property key like `padding` (support.type.property-name.css). */
    @JvmField val STYLE_PROPERTY = GxTokenType("STYLE_PROPERTY")
    /** Catalog-extension property key (support.type.property-name.custom). */
    @JvmField val STYLE_PROPERTY_CUSTOM = GxTokenType("STYLE_PROPERTY_CUSTOM")
    /** `$surface.card`, `$danger`, `$brand.gold` (variable.other.constant.token). */
    @JvmField val DESIGN_TOKEN = GxTokenType("DESIGN_TOKEN")
    /** `#RRGGBB[AA]` / `#RGB[A]` (constant.other.color.rgb-value.hex). */
    @JvmField val HEX_COLOR = GxTokenType("HEX_COLOR")
    /** Malformed `#...` (invalid.illegal.color.hex). */
    @JvmField val INVALID_COLOR = GxTokenType("INVALID_COLOR")
    /** `h`, `both`, `center`, ... (support.constant.property-value.css). */
    @JvmField val STYLE_VALUE_KEYWORD = GxTokenType("STYLE_VALUE_KEYWORD")

    // ---- zone 3: template markup ----
    /** `<` */
    @JvmField val TAG_START = GxTokenType("TAG_START")
    /** `</` */
    @JvmField val TAG_END_OPEN = GxTokenType("TAG_END_OPEN")
    /** `>` */
    @JvmField val TAG_END = GxTokenType("TAG_END")
    /** `/>` */
    @JvmField val TAG_SELF_CLOSE = GxTokenType("TAG_SELF_CLOSE")
    /** Native Catalog widget tag (entity.name.tag.widget). */
    @JvmField val WIDGET_TAG = GxTokenType("WIDGET_TAG")
    /** `Portal`, `PortalOutlet`, `PortalTemplate`, `slot` (entity.name.tag.portal). */
    @JvmField val STRUCTURAL_TAG = GxTokenType("STRUCTURAL_TAG")
    /** User component tag (entity.name.type.component). */
    @JvmField val COMPONENT_TAG = GxTokenType("COMPONENT_TAG")
    /** `tk` in `<tk.TTabs>` (entity.name.namespace). */
    @JvmField val TAG_NAMESPACE = GxTokenType("TAG_NAMESPACE")
    /** `Header` in `<:Header>` (entity.name.tag.slot). */
    @JvmField val SLOT_TAG_NAME = GxTokenType("SLOT_TAG_NAME")
    /** Plain attribute name (entity.other.attribute-name). */
    @JvmField val ATTR_NAME = GxTokenType("ATTR_NAME")
    /** `model` / `class` / `raw` / `let` before `:` (storage.modifier.attribute). */
    @JvmField val ATTR_PREFIX = GxTokenType("ATTR_PREFIX")
    /** `ref` (keyword.other.ref). */
    @JvmField val ATTR_REF = GxTokenType("ATTR_REF")
    /** `@Click` (entity.other.attribute-name.event). */
    @JvmField val EVENT_ATTR = GxTokenType("EVENT_ATTR")
    /** `@tween` / `@transition` (keyword.other.directive). */
    @JvmField val ANIMATION_ATTR = GxTokenType("ANIMATION_ATTR")
    /** Unquoted attribute value (string.unquoted.attribute-value). */
    @JvmField val ATTR_VALUE = GxTokenType("ATTR_VALUE")
    /** `@if`, `@else`, `@for`, `@empty`, `@switch`, `@case`, `@default`, `@key`, `@let`. */
    @JvmField val DIRECTIVE = GxTokenType("DIRECTIVE")
    /** `of` / `track` inside `@for (...)`. */
    @JvmField val DIRECTIVE_KEYWORD = GxTokenType("DIRECTIVE_KEYWORD")
    /** `$event`, `$index`, `$count`, `$first`, `$last`, `$even`, `$odd`. */
    @JvmField val IMPLICIT_VAR = GxTokenType("IMPLICIT_VAR")
    /** `@let` / `let:` / `@for` loop variable declarations. */
    @JvmField val LOCAL_VAR = GxTokenType("LOCAL_VAR")
    /** Free text between tags. */
    @JvmField val TEXT = GxTokenType("TEXT")

    // ---- zone 4: Go expressions ----
    @JvmField val GO_KEYWORD = GxTokenType("GO_KEYWORD")
    /** Predeclared Go types (`string`, `int`, ...). */
    @JvmField val GO_TYPE = GxTokenType("GO_TYPE")
    /** `true`, `false`, `nil`, `iota`. */
    @JvmField val GO_CONSTANT = GxTokenType("GO_CONSTANT")
    /** Identifier immediately followed by `(`. */
    @JvmField val FUNCTION_CALL = GxTokenType("FUNCTION_CALL")

    @JvmField val COMMENTS = TokenSet.create(LINE_COMMENT, BLOCK_COMMENT, IGNORE_DIRECTIVE, RULE_CODE)
    @JvmField val STRINGS = TokenSet.create(STRING, RAW_STRING)
    @JvmField val WHITESPACES = TokenSet.create(WHITE_SPACE)

    /** Tag-name tokens that may follow `<` / `</`. */
    @JvmField val TAG_NAMES = TokenSet.create(WIDGET_TAG, STRUCTURAL_TAG, COMPONENT_TAG, SLOT_TAG_NAME, STYLE_TAG_NAME)
}
