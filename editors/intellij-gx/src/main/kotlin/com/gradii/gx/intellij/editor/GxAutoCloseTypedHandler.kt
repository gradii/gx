package com.gradii.gx.intellij.editor

import com.gradii.gx.intellij.lang.GxFileType
import com.gradii.gx.intellij.lang.GxLanguage
import com.gradii.gx.intellij.lang.GxTokenTypes
import com.gradii.gx.intellij.settings.GxSettings
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.codeInsight.editorActions.TypedHandlerDelegate
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.editor.ex.EditorEx
import com.intellij.openapi.project.Project
import com.intellij.psi.PsiFile

/**
 * Inserts `</Tag>` after the `>` of an opening tag is typed, keeping the caret
 * between `>` and `</Tag>`. Port of `editors/vscode-gx/src/autoClose.ts`, gated by
 * the `autoCloseTags` project setting.
 */
class GxAutoCloseTypedHandler : TypedHandlerDelegate() {
    override fun charTyped(c: Char, project: Project, editor: Editor, file: PsiFile): Result {
        if (c != '>') return Result.CONTINUE
        if (file.language != GxLanguage && file.fileType != GxFileType.INSTANCE) return Result.CONTINUE
        if (!GxSettings.getInstance(project).state.autoCloseTags) return Result.CONTINUE
        if (editor.caretModel.caretCount != 1) return Result.CONTINUE

        val document = editor.document
        val offset = editor.caretModel.offset
        if (offset <= 0 || offset > document.textLength) return Result.CONTINUE
        val chars = document.charsSequence
        if (chars[offset - 1] != '>') return Result.CONTINUE

        // The lexer knows whether this `>` really ends a markup tag (not a Go
        // comparison, string, comment, or `<style>` content).
        if (editor is EditorEx) {
            val it = editor.highlighter.createIterator(offset - 1)
            if (!it.atEnd() && it.tokenType != GxTokenTypes.TAG_END) return Result.CONTINUE
        }

        val line = document.getLineNumber(offset)
        val lineStart = document.getLineStartOffset(line)
        if (chars.subSequence(lineStart, offset).toString().trimStart().startsWith("//")) return Result.CONTINUE

        val fromLine = maxOf(0, line - LOOKBEHIND_LINES)
        val textBefore = chars.subSequence(document.getLineStartOffset(fromLine), offset).toString()
        val tag = GxPaths.tagToAutoClose(textBefore) ?: return Result.CONTINUE

        val after = chars.subSequence(offset, document.getLineEndOffset(line)).toString()
        if (after.trimStart().startsWith("</$tag")) return Result.CONTINUE

        document.insertString(offset, "</$tag>")
        editor.caretModel.moveToOffset(offset)
        return Result.STOP
    }

    private companion object {
        const val LOOKBEHIND_LINES = 40
    }
}
