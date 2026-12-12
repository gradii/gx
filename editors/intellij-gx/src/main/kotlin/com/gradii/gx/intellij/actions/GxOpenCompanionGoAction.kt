// New code: switch between <stem>.gx and its hand-written <stem>.go companion (also from
// <stem>_gx.go), mirroring editors/vscode-gx/src/extension.ts openCompanionGo.

// The synchronous FileEditorManager/OpenInRightSplitAction open APIs are deprecated in GO-263 in
// favor of suspend/navigation overloads that IU-251 (sinceBuild) does not have.
@file:Suppress("DEPRECATION")

package com.gradii.gx.intellij.actions

import com.gradii.gx.intellij.util.GxPaths
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.Messages
import com.intellij.openapi.util.io.FileUtil
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VfsUtil
import com.intellij.openapi.vfs.VfsUtilCore
import com.intellij.openapi.vfs.VirtualFile
import java.io.File
import java.io.IOException

/** GxOpenCompanionGoAction: `.gx` -> `<stem>.go` (offering to create it); `.go` / `_gx.go` -> `<stem>.gx`. */
class GxOpenCompanionGoAction : DumbAwareAction() {

    override fun getActionUpdateThread(): ActionUpdateThread = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        val file = e.getData(CommonDataKeys.VIRTUAL_FILE)
        e.presentation.isEnabledAndVisible = e.project != null && file != null && when (GxFileKind.of(file)) {
            GxFileKind.GX -> true
            GxFileKind.GO, GxFileKind.GENERATED -> GxFileKind.sibling(file, GxPaths.companionPaths(file.path).gx) != null
            GxFileKind.OTHER -> false
        }
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val file = e.getData(CommonDataKeys.VIRTUAL_FILE) ?: return
        val c = GxPaths.companionPaths(file.path)
        when (GxFileKind.of(file)) {
            GxFileKind.GO, GxFileKind.GENERATED -> {
                val gx = GxFileKind.findLocal(c.gx)
                if (gx != null) {
                    open(project, gx)
                } else {
                    Messages.showInfoMessage(project, "No ${File(c.gx).name} next to ${file.name}.", "gx")
                }
            }
            GxFileKind.GX -> {
                val go = GxFileKind.findLocal(c.go)
                if (go != null) {
                    open(project, go)
                } else {
                    createCompanion(project, file, File(c.go).name)
                }
            }
            GxFileKind.OTHER -> Messages.showInfoMessage(project, "Not a .gx / .go file.", "gx")
        }
    }

    private fun createCompanion(project: Project, gxFile: VirtualFile, goName: String) {
        val answer = Messages.showYesNoDialog(
            project,
            "$goName does not exist. Create the companion state file?",
            "gx: Create Companion Go File",
            "Create",
            "Cancel",
            Messages.getQuestionIcon(),
        )
        if (answer != Messages.YES) return
        val parent = gxFile.parent ?: return
        val src = FileDocumentManager.getInstance().getDocument(gxFile)?.text
            ?: runCatching { VfsUtilCore.loadText(gxFile) }.getOrDefault("")
        val pkg = GxPaths.packageNameOf(src) ?: parent.name.replace(Regex("[^A-Za-z0-9_]"), "_").ifEmpty { "main" }
        val content = "package $pkg\n"
        val created = try {
            WriteCommandAction.writeCommandAction(project)
                .withName("Create $goName")
                .compute<VirtualFile, IOException> {
                    val vf = parent.findChild(goName) ?: parent.createChildData(this, goName)
                    VfsUtil.saveText(vf, content)
                    vf
                }
        } catch (ex: IOException) {
            Messages.showErrorDialog(project, "Cannot create $goName: ${ex.message}", "gx")
            return
        }
        VfsUtil.markDirtyAndRefresh(false, false, false, created)
        FileEditorManager.getInstance(project).openTextEditor(OpenFileDescriptor(project, created, content.length), true)
    }

    private fun open(project: Project, file: VirtualFile) {
        FileEditorManager.getInstance(project).openTextEditor(OpenFileDescriptor(project, file), true)
    }
}

/** GxFileKind classifies a file as a member of the `.gx` / `.go` / `_gx.go` companion triple. */
internal enum class GxFileKind {
    GX, GO, GENERATED, OTHER;

    companion object {
        fun of(file: VirtualFile): GxFileKind = of(file.name)

        fun of(name: String): GxFileKind = when {
            name.endsWith("_gx.go") -> GENERATED
            name.endsWith(".gx") -> GX
            name.endsWith(".go") -> GO
            else -> OTHER
        }

        /** sibling looks up [path]'s file name next to [file] in the VFS without refreshing. */
        fun sibling(file: VirtualFile, path: String): VirtualFile? = file.parent?.findChild(File(path).name)

        /** findLocal finds a local file by OS path, refreshing the VFS if it is not known yet. */
        fun findLocal(path: String): VirtualFile? {
            val p = FileUtil.toSystemIndependentName(path)
            val lfs = LocalFileSystem.getInstance()
            return lfs.findFileByPath(p)?.takeIf { it.isValid } ?: lfs.refreshAndFindFileByPath(p)
        }
    }
}
