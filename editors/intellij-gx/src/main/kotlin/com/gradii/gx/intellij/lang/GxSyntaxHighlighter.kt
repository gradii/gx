package com.gradii.gx.intellij.lang

import com.gradii.gx.intellij.lang.GxTokenTypes as T
import com.intellij.lexer.Lexer
import com.intellij.openapi.editor.DefaultLanguageHighlighterColors as D
import com.intellij.openapi.editor.HighlighterColors
import com.intellij.openapi.editor.colors.TextAttributesKey
import com.intellij.openapi.editor.colors.TextAttributesKey.createTextAttributesKey
import com.intellij.openapi.fileTypes.SyntaxHighlighterBase
import com.intellij.psi.tree.IElementType

/** Maps [GxLexer] tokens to color-scheme keys (Settings → Editor → Color Scheme → gx). */
class GxSyntaxHighlighter : SyntaxHighlighterBase() {
    override fun getHighlightingLexer(): Lexer = GxLexer()

    // Non-null parameter: GO-263 annotates it @NotNull (IU-251 leaves it a platform type).
    override fun getTokenHighlights(tokenType: IElementType): Array<TextAttributesKey> =
        pack(ATTRIBUTES[tokenType])

    companion object {
        // shared
        @JvmField val LINE_COMMENT = createTextAttributesKey("GX_LINE_COMMENT", D.LINE_COMMENT)
        @JvmField val BLOCK_COMMENT = createTextAttributesKey("GX_BLOCK_COMMENT", D.BLOCK_COMMENT)
        @JvmField val IGNORE_DIRECTIVE = createTextAttributesKey("GX_IGNORE_DIRECTIVE", D.DOC_COMMENT_TAG)
        @JvmField val RULE_CODE = createTextAttributesKey("GX_RULE_CODE", D.DOC_COMMENT_TAG_VALUE)
        @JvmField val STRING = createTextAttributesKey("GX_STRING", D.STRING)
        @JvmField val NUMBER = createTextAttributesKey("GX_NUMBER", D.NUMBER)
        @JvmField val DURATION = createTextAttributesKey("GX_DURATION", D.NUMBER)
        @JvmField val BOOLEAN = createTextAttributesKey("GX_BOOLEAN", D.KEYWORD)
        @JvmField val IDENTIFIER = createTextAttributesKey("GX_IDENTIFIER", D.IDENTIFIER)
        @JvmField val OPERATOR = createTextAttributesKey("GX_OPERATOR", D.OPERATION_SIGN)
        @JvmField val PARENTHESES = createTextAttributesKey("GX_PARENTHESES", D.PARENTHESES)
        @JvmField val BRACKETS = createTextAttributesKey("GX_BRACKETS", D.BRACKETS)
        @JvmField val BRACES = createTextAttributesKey("GX_BRACES", D.BRACES)
        @JvmField val BLOCK_BRACES = createTextAttributesKey("GX_BLOCK_BRACES", D.BRACES)
        @JvmField val EXPR_BRACES = createTextAttributesKey("GX_EXPR_BRACES", D.BRACES)
        @JvmField val COMMA = createTextAttributesKey("GX_COMMA", D.COMMA)
        @JvmField val DOT = createTextAttributesKey("GX_DOT", D.DOT)
        @JvmField val SEMICOLON = createTextAttributesKey("GX_SEMICOLON", D.SEMICOLON)
        @JvmField val BAD_CHARACTER = createTextAttributesKey("GX_BAD_CHARACTER", HighlighterColors.BAD_CHARACTER)

        // zone 1
        @JvmField val COMPONENT_KEYWORD = createTextAttributesKey("GX_COMPONENT_KEYWORD", D.KEYWORD)
        @JvmField val COMPONENT_NAME = createTextAttributesKey("GX_COMPONENT_NAME", D.FUNCTION_DECLARATION)
        @JvmField val PACKAGE_NAME = createTextAttributesKey("GX_PACKAGE_NAME", D.CLASS_NAME)
        @JvmField val PARAM_MODIFIER = createTextAttributesKey("GX_PARAM_MODIFIER", D.KEYWORD)
        @JvmField val PARAM_NAME = createTextAttributesKey("GX_PARAM_NAME", D.PARAMETER)
        @JvmField val EVENT_NAME = createTextAttributesKey("GX_EVENT_NAME", D.FUNCTION_DECLARATION)
        @JvmField val SLOT_NAME = createTextAttributesKey("GX_SLOT_NAME", D.MARKUP_TAG)
        @JvmField val STATE_KEYWORD = createTextAttributesKey("GX_STATE_KEYWORD", D.KEYWORD)

        // zone 2
        @JvmField val STYLE_SELECTOR = createTextAttributesKey("GX_STYLE_SELECTOR", D.CLASS_NAME)
        @JvmField val STYLE_NESTING = createTextAttributesKey("GX_STYLE_NESTING", D.KEYWORD)
        @JvmField val STYLE_PSEUDO = createTextAttributesKey("GX_STYLE_PSEUDO", D.METADATA)
        @JvmField val STYLE_PROPERTY = createTextAttributesKey("GX_STYLE_PROPERTY", D.INSTANCE_FIELD)
        @JvmField val STYLE_PROPERTY_CUSTOM = createTextAttributesKey("GX_STYLE_PROPERTY_CUSTOM", D.INSTANCE_FIELD)
        @JvmField val DESIGN_TOKEN = createTextAttributesKey("GX_DESIGN_TOKEN", D.CONSTANT)
        @JvmField val HEX_COLOR = createTextAttributesKey("GX_HEX_COLOR", D.NUMBER)
        @JvmField val INVALID_COLOR = createTextAttributesKey("GX_INVALID_COLOR", HighlighterColors.BAD_CHARACTER)
        @JvmField val STYLE_VALUE_KEYWORD = createTextAttributesKey("GX_STYLE_VALUE_KEYWORD", D.PREDEFINED_SYMBOL)

        // zone 3
        @JvmField val TAG_DELIMITER = createTextAttributesKey("GX_TAG_DELIMITER", D.MARKUP_TAG)
        @JvmField val STYLE_TAG = createTextAttributesKey("GX_STYLE_TAG", D.MARKUP_TAG)
        @JvmField val WIDGET_TAG = createTextAttributesKey("GX_WIDGET_TAG", D.MARKUP_TAG)
        @JvmField val STRUCTURAL_TAG = createTextAttributesKey("GX_STRUCTURAL_TAG", D.KEYWORD)
        @JvmField val COMPONENT_TAG = createTextAttributesKey("GX_COMPONENT_TAG", D.CLASS_REFERENCE)
        @JvmField val TAG_NAMESPACE = createTextAttributesKey("GX_TAG_NAMESPACE", D.IDENTIFIER)
        @JvmField val SLOT_TAG_NAME = createTextAttributesKey("GX_SLOT_TAG_NAME", D.MARKUP_ENTITY)
        @JvmField val ATTR_NAME = createTextAttributesKey("GX_ATTR_NAME", D.MARKUP_ATTRIBUTE)
        @JvmField val ATTR_PREFIX = createTextAttributesKey("GX_ATTR_PREFIX", D.KEYWORD)
        @JvmField val ATTR_REF = createTextAttributesKey("GX_ATTR_REF", D.KEYWORD)
        @JvmField val EVENT_ATTR = createTextAttributesKey("GX_EVENT_ATTR", D.METADATA)
        @JvmField val ANIMATION_ATTR = createTextAttributesKey("GX_ANIMATION_ATTR", D.METADATA)
        @JvmField val ATTR_VALUE = createTextAttributesKey("GX_ATTR_VALUE", D.STRING)
        @JvmField val DIRECTIVE = createTextAttributesKey("GX_DIRECTIVE", D.KEYWORD)
        @JvmField val DIRECTIVE_KEYWORD = createTextAttributesKey("GX_DIRECTIVE_KEYWORD", D.KEYWORD)
        @JvmField val IMPLICIT_VAR = createTextAttributesKey("GX_IMPLICIT_VAR", D.PREDEFINED_SYMBOL)
        @JvmField val LOCAL_VAR = createTextAttributesKey("GX_LOCAL_VAR", D.LOCAL_VARIABLE)
        @JvmField val TEXT = createTextAttributesKey("GX_TEXT", HighlighterColors.TEXT)

        // zone 4
        @JvmField val GO_KEYWORD = createTextAttributesKey("GX_GO_KEYWORD", D.KEYWORD)
        @JvmField val GO_TYPE = createTextAttributesKey("GX_GO_TYPE", D.KEYWORD)
        @JvmField val GO_CONSTANT = createTextAttributesKey("GX_GO_CONSTANT", D.KEYWORD)
        @JvmField val FUNCTION_CALL = createTextAttributesKey("GX_FUNCTION_CALL", D.FUNCTION_CALL)

        private val ATTRIBUTES: Map<IElementType, TextAttributesKey> = buildMap {
            put(T.LINE_COMMENT, LINE_COMMENT)
            put(T.BLOCK_COMMENT, BLOCK_COMMENT)
            put(T.IGNORE_DIRECTIVE, IGNORE_DIRECTIVE)
            put(T.RULE_CODE, RULE_CODE)
            put(T.STRING, STRING)
            put(T.RAW_STRING, STRING)
            put(T.NUMBER, NUMBER)
            put(T.DURATION, DURATION)
            put(T.BOOLEAN, BOOLEAN)
            put(T.IDENTIFIER, IDENTIFIER)
            put(T.OPERATOR, OPERATOR)
            put(T.EQ, OPERATOR)
            put(T.LPAREN, PARENTHESES)
            put(T.RPAREN, PARENTHESES)
            put(T.LBRACKET, BRACKETS)
            put(T.RBRACKET, BRACKETS)
            put(T.LBRACE, BRACES)
            put(T.RBRACE, BRACES)
            put(T.BLOCK_LBRACE, BLOCK_BRACES)
            put(T.BLOCK_RBRACE, BLOCK_BRACES)
            put(T.EXPR_LBRACE, EXPR_BRACES)
            put(T.EXPR_RBRACE, EXPR_BRACES)
            put(T.COMMA, COMMA)
            put(T.DOT, DOT)
            put(T.SEMICOLON, SEMICOLON)
            put(T.BAD_CHARACTER, BAD_CHARACTER)

            put(T.COMPONENT_KEYWORD, COMPONENT_KEYWORD)
            put(T.COMPONENT_NAME, COMPONENT_NAME)
            put(T.PACKAGE_NAME, PACKAGE_NAME)
            put(T.PARAM_MODIFIER, PARAM_MODIFIER)
            put(T.PARAM_NAME, PARAM_NAME)
            put(T.EVENT_NAME, EVENT_NAME)
            put(T.SLOT_NAME, SLOT_NAME)
            put(T.STATE_KEYWORD, STATE_KEYWORD)

            put(T.STYLE_TAG_NAME, STYLE_TAG)
            put(T.STYLE_SELECTOR, STYLE_SELECTOR)
            put(T.STYLE_NESTING, STYLE_NESTING)
            put(T.STYLE_PSEUDO, STYLE_PSEUDO)
            put(T.STYLE_PROPERTY, STYLE_PROPERTY)
            put(T.STYLE_PROPERTY_CUSTOM, STYLE_PROPERTY_CUSTOM)
            put(T.DESIGN_TOKEN, DESIGN_TOKEN)
            put(T.HEX_COLOR, HEX_COLOR)
            put(T.INVALID_COLOR, INVALID_COLOR)
            put(T.STYLE_VALUE_KEYWORD, STYLE_VALUE_KEYWORD)

            put(T.TAG_START, TAG_DELIMITER)
            put(T.TAG_END_OPEN, TAG_DELIMITER)
            put(T.TAG_END, TAG_DELIMITER)
            put(T.TAG_SELF_CLOSE, TAG_DELIMITER)
            put(T.WIDGET_TAG, WIDGET_TAG)
            put(T.STRUCTURAL_TAG, STRUCTURAL_TAG)
            put(T.COMPONENT_TAG, COMPONENT_TAG)
            put(T.TAG_NAMESPACE, TAG_NAMESPACE)
            put(T.SLOT_TAG_NAME, SLOT_TAG_NAME)
            put(T.ATTR_NAME, ATTR_NAME)
            put(T.ATTR_PREFIX, ATTR_PREFIX)
            put(T.ATTR_REF, ATTR_REF)
            put(T.EVENT_ATTR, EVENT_ATTR)
            put(T.ANIMATION_ATTR, ANIMATION_ATTR)
            put(T.ATTR_VALUE, ATTR_VALUE)
            put(T.DIRECTIVE, DIRECTIVE)
            put(T.DIRECTIVE_KEYWORD, DIRECTIVE_KEYWORD)
            put(T.IMPLICIT_VAR, IMPLICIT_VAR)
            put(T.LOCAL_VAR, LOCAL_VAR)
            put(T.TEXT, TEXT)

            put(T.GO_KEYWORD, GO_KEYWORD)
            put(T.GO_TYPE, GO_TYPE)
            put(T.GO_CONSTANT, GO_CONSTANT)
            put(T.FUNCTION_CALL, FUNCTION_CALL)
        }
    }
}
