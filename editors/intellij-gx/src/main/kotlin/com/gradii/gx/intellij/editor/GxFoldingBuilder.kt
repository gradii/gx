package com.gradii.gx.intellij.editor

import com.gradii.gx.intellij.lang.GxTokenTypes as T
import com.intellij.lang.ASTNode
import com.intellij.lang.folding.FoldingBuilderEx
import com.intellij.lang.folding.FoldingDescriptor
import com.intellij.openapi.editor.Document
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.util.TextRange
import com.intellij.psi.PsiElement
import com.intellij.psi.TokenType

/**
 * Folds `<style>...</style>`, multi-line block comments, multi-line component /
 * directive `{ ... }` blocks and embedded expressions, and multi-line tags
 * (`<Tag ...>...</Tag>` and multi-line self-closing `<Tag ... />`).
 *
 * Works on the flat token list produced by [com.gradii.gx.intellij.lang.GxParserDefinition].
 */
class GxFoldingBuilder : FoldingBuilderEx(), DumbAware {
    private class OpenTag(val node: ASTNode, val start: Int, val name: String)

    override fun buildFoldRegions(root: PsiElement, document: Document, quick: Boolean): Array<FoldingDescriptor> {
        val tokens = root.node.getChildren(null).filter { it.elementType != TokenType.WHITE_SPACE }
        val out = ArrayList<FoldingDescriptor>()
        val braces = ArrayList<ASTNode>()
        val tags = ArrayList<OpenTag>()

        fun multiLine(start: Int, end: Int): Boolean =
            end > start && end <= document.textLength && document.getLineNumber(start) != document.getLineNumber(end)

        fun add(node: ASTNode, start: Int, end: Int, placeholder: String) {
            if (multiLine(start, end)) out.add(FoldingDescriptor(node, TextRange(start, end), null, placeholder))
        }

        var i = 0
        while (i < tokens.size) {
            val tok = tokens[i]
            when (tok.elementType) {
                T.BLOCK_COMMENT -> add(tok, tok.startOffset, tok.textRange.endOffset, "/*...*/")
                T.BLOCK_LBRACE, T.EXPR_LBRACE -> braces.add(tok)
                T.BLOCK_RBRACE, T.EXPR_RBRACE -> {
                    val open = if (tok.elementType == T.BLOCK_RBRACE) T.BLOCK_LBRACE else T.EXPR_LBRACE
                    val idx = braces.indexOfLast { it.elementType == open }
                    if (idx >= 0) {
                        val l = braces[idx]
                        while (braces.size > idx) braces.removeAt(braces.size - 1)
                        add(l, l.startOffset, tok.textRange.endOffset, "{...}")
                    }
                }
                T.TAG_START -> {
                    val (name, nameEnd) = tagName(tokens, i + 1)
                    if (name != null) {
                        // Find the end of the opening tag.
                        var j = nameEnd
                        while (j < tokens.size) {
                            val t = tokens[j].elementType
                            if (t == T.TAG_END || t == T.TAG_SELF_CLOSE || t == T.TAG_START || t == T.TAG_END_OPEN) break
                            j++
                        }
                        val endTok = tokens.getOrNull(j)
                        when (endTok?.elementType) {
                            T.TAG_SELF_CLOSE -> add(tok, tok.startOffset, endTok.textRange.endOffset, "<$name .../>")
                            T.TAG_END -> tags.add(OpenTag(tok, tok.startOffset, name))
                            else -> {}
                        }
                        i = if (endTok != null && (endTok.elementType == T.TAG_END || endTok.elementType == T.TAG_SELF_CLOSE)) j else nameEnd - 1
                    }
                }
                T.TAG_END_OPEN -> {
                    val (name, nameEnd) = tagName(tokens, i + 1)
                    if (name != null) {
                        val endTok = tokens.getOrNull(nameEnd)
                        val closeEnd = if (endTok?.elementType == T.TAG_END) endTok.textRange.endOffset else tokens[nameEnd - 1].textRange.endOffset
                        val idx = tags.indexOfLast { it.name == name }
                        if (idx >= 0) {
                            val open = tags[idx]
                            while (tags.size > idx) tags.removeAt(tags.size - 1)
                            val placeholder = if (name == "style") "<style>...</style>" else "<$name>...</$name>"
                            add(open.node, open.start, closeEnd, placeholder)
                        }
                        i = if (endTok?.elementType == T.TAG_END) nameEnd else nameEnd - 1
                    }
                }
            }
            i++
        }
        return out.toTypedArray()
    }

    /** Reads `Name`, `ns.Name`, `:Slot` or `style` starting at token [from]; returns (name, index after name). */
    private fun tagName(tokens: List<ASTNode>, from: Int): Pair<String?, Int> {
        var j = from
        val sb = StringBuilder()
        if (tokens.getOrNull(j)?.elementType == T.COLON && tokens.getOrNull(j + 1)?.elementType == T.SLOT_TAG_NAME) {
            return ":" + tokens[j + 1].text to j + 2
        }
        while (j < tokens.size && tokens[j].elementType == T.TAG_NAMESPACE && tokens.getOrNull(j + 1)?.elementType == T.DOT) {
            sb.append(tokens[j].text).append('.')
            j += 2
        }
        val t = tokens.getOrNull(j) ?: return null to from
        if (t.elementType !in T.TAG_NAMES) return null to from
        sb.append(t.text)
        return sb.toString() to j + 1
    }

    override fun getPlaceholderText(node: ASTNode): String = "..."

    override fun isCollapsedByDefault(node: ASTNode): Boolean = false
}
