// New code: open <stem>_gx.go (the `gx generate` AOT output) in a right split, mirroring
// editors/vscode-gx/src/extension.ts openGeneratedGo (ViewColumn.Beside).

package com.gradii.gx.intellij.actions

import com.gradii.gx.intellij.lsp.GxNotifications
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.ActionPlaces
import com.intellij.openapi.actionSystem.ActionUiKind
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.DataContext
import com.intellij.openapi.actionSystem.ex.ActionUtil
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.Messages
import com.intellij.openapi.vfs.VirtualFile
import java.io.File

/** GxOpenGeneratedGoAction opens `<stem>_gx.go` beside the `.gx` editor, offering `gx generate .` if missing. */
class GxOpenGeneratedGoAction : DumbAwareAction() {

    override fun getActionUpdateThread(): ActionUpdateThread = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        val file = e.getData(CommonDataKeys.VIRTUAL_FILE)
        e.presentation.isEnabledAndVisible = e.project != null && file != null && when (GxFileKind.of(file)) {
            GxFileKind.GX -> true
            GxFileKind.GO -> GxFileKind.sibling(file, GxPaths.companionPaths(file.path).gx) != null
            GxFileKind.GENERATED, GxFileKind.OTHER -> false
        }
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val file = e.getData(CommonDataKeys.VIRTUAL_FILE) ?: return
        val generatedPath = GxPaths.companionPaths(file.path).generated
        GxFileKind.findLocal(generatedPath)?.let {
            openBeside(project, it)
            return
        }
        val name = File(generatedPath).name
        val answer = Messages.showYesNoDialog(
            project,
            "$name has not been generated yet. Run gx generate . in ${file.parent?.name ?: "this directory"}?",
            "gx: Generated File Missing",
            "Run gx generate",
            "Cancel",
            Messages.getQuestionIcon(),
        )
        if (answer != Messages.YES) return
        val dir = file.parent?.path ?: return
        FileDocumentManager.getInstance().saveAllDocuments()
        GxCli.generate(project, dir, listOf(".")) { ok, out ->
            val generated = if (ok) GxFileKind.findLocal(generatedPath) else null
            if (generated != null) {
                openBeside(project, generated)
            } else {
                GxNotifications.notify(
                    project,
                    "gx generate failed",
                    out.ifBlank { "$name was not produced." },
                    NotificationType.ERROR,
                )
            }
        }
    }

    /** openBeside opens [file] in a right (vertical) split via public ActionManager API, falling back to a regular editor tab. */
    private fun openBeside(project: Project, file: VirtualFile) {
        if (project.isDisposed) return
        val descriptor = OpenFileDescriptor(project, file)
        val splitAction = ActionManager.getInstance().getAction("OpenInRightSplit")
        if (splitAction != null) {
            val ctx = DataContext { dataId ->
                when {
                    CommonDataKeys.PROJECT.`is`(dataId) -> project
                    CommonDataKeys.VIRTUAL_FILE.`is`(dataId) -> file
                    CommonDataKeys.VIRTUAL_FILE_ARRAY.`is`(dataId) -> arrayOf(file)
                    CommonDataKeys.NAVIGATABLE.`is`(dataId) -> descriptor
                    else -> null
                }
            }
            runCatching {
                val event = AnActionEvent.createEvent(splitAction, ctx, null, ActionPlaces.UNKNOWN, ActionUiKind.NONE, null)
                ActionUtil.performActionDumbAwareWithCallbacks(splitAction, event)
            }
        }
        if (!FileEditorManager.getInstance(project).isFileOpen(file)) {
            descriptor.navigate(true)
        }
    }
}
