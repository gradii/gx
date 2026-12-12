// New code: IntelliJ Platform LSP client entry point for `gx lsp --stdio` (no VS Code counterpart
// beyond editors/vscode-gx/src/extension.ts startServer/restartServer).

// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION", "OVERRIDE_DEPRECATION")

package com.gradii.gx.intellij.lsp

import com.gradii.gx.intellij.GxIcons
import com.gradii.gx.intellij.settings.GxConfigurable
import com.gradii.gx.intellij.settings.GxSettings
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.platform.lsp.api.LspServer
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.platform.lsp.api.LspServerSupportProvider
import com.intellij.platform.lsp.api.lsWidget.LspServerWidgetItem
import com.intellij.ui.EditorNotifications

/**
 * GxLspServerSupportProvider starts one project-wide `gx lsp` server as soon as a `.gx` file is
 * opened and a `gx` binary resolves (otherwise [GxMissingBinaryNotificationProvider] offers to install it).
 */
class GxLspServerSupportProvider : LspServerSupportProvider {

    override fun fileOpened(
        project: Project,
        file: VirtualFile,
        serverStarter: LspServerSupportProvider.LspServerStarter,
    ) {
        if (file.extension != "gx") return
        val settings = GxSettings.getInstance(project)
        val app = ApplicationManager.getApplication()
        if (!app.isDispatchThread) {
            // Equivalent to GxPaths.resolveGxBinary(state.gxPath, project.basePath) != null (cached).
            if (settings.resolveGxBinary() != null) {
                serverStarter.ensureServerStarted(GxLspServerDescriptor(project))
            }
            return
        }
        // On the EDT never block on PATH / `go env GOPATH` probing: use the cache, else resolve async.
        val cached = settings.cachedGxBinary()
        if (cached != null) {
            if (cached.path != null) serverStarter.ensureServerStarted(GxLspServerDescriptor(project))
            return
        }
        app.executeOnPooledThread {
            if (project.isDisposed || settings.resolveGxBinary() == null) return@executeOnPooledThread
            app.invokeLater({
                LspServerManager.getInstance(project)
                    .ensureServerStarted(GxLspServerSupportProvider::class.java, GxLspServerDescriptor(project))
            }, project.disposed)
        }
    }

    /** Shows the `gx` server in the IDE status-bar language services widget (settings link -> gx page). */
    override fun createLspServerWidgetItem(lspServer: LspServer, currentFile: VirtualFile?): LspServerWidgetItem =
        LspServerWidgetItem(lspServer, currentFile, GxIcons.FILE, GxConfigurable::class.java)

    companion object {
        /**
         * restart drops the cached `gx` lookup, refreshes editor banners and restarts `gx lsp`
         * (`stopAndRestartIfNeeded` re-runs [fileOpened] for every open `.gx` file).
         */
        @JvmStatic
        fun restart(project: Project) {
            if (project.isDisposed) return
            GxSettings.getInstance(project).invalidateBinaryCache()
            EditorNotifications.getInstance(project).updateAllNotifications()
            LspServerManager.getInstance(project).stopAndRestartIfNeeded(GxLspServerSupportProvider::class.java)
        }
    }
}
