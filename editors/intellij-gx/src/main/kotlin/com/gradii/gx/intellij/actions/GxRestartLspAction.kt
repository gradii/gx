// New code: Tools | gx | Restart Language Server (VS Code `gx.restartServer`).

// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION")

package com.gradii.gx.intellij.actions

import com.gradii.gx.intellij.lsp.GxLspServerSupportProvider
import com.gradii.gx.intellij.settings.GxSettings
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.ui.EditorNotifications

/** GxRestartLspAction stops every `gx lsp` server of the project and restarts it for open `.gx` files. */
class GxRestartLspAction : DumbAwareAction() {

    override fun getActionUpdateThread(): ActionUpdateThread = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        e.presentation.isEnabledAndVisible = e.project != null
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        GxSettings.getInstance(project).invalidateBinaryCache()
        EditorNotifications.getInstance(project).updateAllNotifications()
        LspServerManager.getInstance(project).stopAndRestartIfNeeded(GxLspServerSupportProvider::class.java)
    }
}
