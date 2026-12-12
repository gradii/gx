// New code: after saving a `.gx` buffer, `gx lsp` (didSave + --generate-on-save) rewrites
// <stem>_gx.go on disk; refresh it in the VFS so GoLand's Go plugin re-indexes it immediately.

package com.gradii.gx.intellij.lsp

import com.gradii.gx.intellij.settings.GxSettings
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.openapi.editor.Document
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileDocumentManagerListener
import com.intellij.openapi.project.Project
import com.intellij.openapi.project.ProjectLocator
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.util.concurrency.AppExecutorUtil
import java.io.File
import java.util.concurrent.TimeUnit

/**
 * GxSaveVfsRefreshListener schedules a short delayed refresh of `<stem>_gx.go` whenever a `.gx`
 * document is saved with generate-on-save enabled. Works when registered as a project or application listener.
 */
class GxSaveVfsRefreshListener(private val project: Project?) : FileDocumentManagerListener {

    constructor() : this(null)

    override fun beforeDocumentSaving(document: Document) {
        val file = FileDocumentManager.getInstance().getFile(document) ?: return
        if (file.extension != "gx" || !file.isInLocalFileSystem) return
        val owner = runCatching { ProjectLocator.getInstance().guessProjectForFile(file) }.getOrNull()
        val target = project ?: owner ?: return
        if (project != null && owner != null && owner != project) return
        if (target.isDisposed || !GxSettings.getInstance(target).state.generateOnSave) return

        val generated = File(GxPaths.companionPaths(file.path).generated)
        val refresh = Runnable {
            if (!target.isDisposed) {
                LocalFileSystem.getInstance().refreshIoFiles(listOf(generated), true, false, null)
            }
        }
        // The save reaches gx lsp as didSave right after this callback; generation is usually done
        // within ~350ms, with later passes for large packages / slow first gopls start. Anything
        // slower still is picked up by the IDE's regular VFS refresh (frame activation, etc.).
        val scheduler = AppExecutorUtil.getAppScheduledExecutorService()
        for (delay in REFRESH_DELAYS_MS) {
            scheduler.schedule(refresh, delay, TimeUnit.MILLISECONDS)
        }
    }

    private companion object {
        val REFRESH_DELAYS_MS = longArrayOf(350L, 1500L, 5000L)
    }
}
