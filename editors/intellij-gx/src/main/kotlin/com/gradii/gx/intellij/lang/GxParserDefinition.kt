package com.gradii.gx.intellij.lang

import com.intellij.extapi.psi.ASTWrapperPsiElement
import com.intellij.extapi.psi.PsiFileBase
import com.intellij.lang.ASTNode
import com.intellij.lang.ParserDefinition
import com.intellij.lang.PsiParser
import com.intellij.lexer.Lexer
import com.intellij.openapi.fileTypes.FileType
import com.intellij.openapi.project.Project
import com.intellij.psi.FileViewProvider
import com.intellij.psi.PsiElement
import com.intellij.psi.PsiFile
import com.intellij.psi.tree.IFileElementType
import com.intellij.psi.tree.TokenSet

/** Flat PSI file for `.gx`: every lexer token is a leaf directly under the file node. */
class GxFile(viewProvider: FileViewProvider) : PsiFileBase(viewProvider, GxLanguage) {
    override fun getFileType(): FileType = GxFileType.INSTANCE

    override fun toString(): String = "gx File"
}

/**
 * Minimal parser definition: semantic analysis comes from `gx lsp`, so the PSI tree
 * is a flat token list that still powers folding, brace matching, commenting and
 * line markers.
 */
class GxParserDefinition : ParserDefinition {
    override fun createLexer(project: Project?): Lexer = GxLexer()

    override fun createParser(project: Project?): PsiParser = PsiParser { root, builder ->
        val marker = builder.mark()
        while (!builder.eof()) builder.advanceLexer()
        marker.done(root)
        builder.treeBuilt
    }

    override fun getFileNodeType(): IFileElementType = FILE

    override fun getWhitespaceTokens(): TokenSet = GxTokenTypes.WHITESPACES

    override fun getCommentTokens(): TokenSet = GxTokenTypes.COMMENTS

    override fun getStringLiteralElements(): TokenSet = GxTokenTypes.STRINGS

    override fun createElement(node: ASTNode): PsiElement = ASTWrapperPsiElement(node)

    override fun createFile(viewProvider: FileViewProvider): PsiFile = GxFile(viewProvider)

    companion object {
        @JvmField
        val FILE = IFileElementType(GxLanguage)
    }
}
