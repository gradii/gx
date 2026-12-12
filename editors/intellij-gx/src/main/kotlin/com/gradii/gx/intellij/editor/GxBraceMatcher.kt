package com.gradii.gx.intellij.editor

import com.gradii.gx.intellij.lang.GxTokenTypes as T
import com.intellij.lang.BracePair
import com.intellij.lang.PairedBraceMatcher
import com.intellij.psi.PsiFile
import com.intellij.psi.tree.IElementType

/** Matches `()`, `[]`, Go/style `{}`, template block `{}` and embedded expression `{}`. */
class GxBraceMatcher : PairedBraceMatcher {
    override fun getPairs(): Array<BracePair> = PAIRS

    override fun isPairedBracesAllowedBeforeType(lbraceType: IElementType, contextType: IElementType?): Boolean = true

    override fun getCodeConstructStart(file: PsiFile?, openingBraceOffset: Int): Int = openingBraceOffset

    companion object {
        private val PAIRS = arrayOf(
            BracePair(T.LPAREN, T.RPAREN, false),
            BracePair(T.LBRACKET, T.RBRACKET, false),
            BracePair(T.LBRACE, T.RBRACE, true),
            BracePair(T.BLOCK_LBRACE, T.BLOCK_RBRACE, true),
            BracePair(T.EXPR_LBRACE, T.EXPR_RBRACE, false),
        )
    }
}
