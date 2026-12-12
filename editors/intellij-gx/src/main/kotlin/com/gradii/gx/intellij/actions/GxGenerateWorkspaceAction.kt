// New code: Tools | gx | Generate Workspace (`gx generate ./...`), mirroring
// editors/vscode-gx/src/extension.ts generateWorkspace / runGenerate.

package com.gradii.gx.intellij.actions

import com.gradii.gx.intellij.lsp.GxInstaller
import com.gradii.gx.intellij.lsp.GxNotifications
import com.gradii.gx.intellij.settings.GxSettings
import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.execution.process.CapturingProcessHandler
import com.intellij.execution.process.ProcessOutput
import com.intellij.notification.NotificationAction
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.progress.ProgressIndicator
import com.intellij.openapi.progress.ProgressManager
import com.intellij.openapi.progress.Task
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.LocalFileSystem
import java.io.File
import java.nio.charset.StandardCharsets

/** GxGenerateWorkspaceAction runs `gx generate ./...` in the project root in the background. */
class GxGenerateWorkspaceAction : DumbAwareAction() {

    override fun getActionUpdateThread(): ActionUpdateThread = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        e.presentation.isEnabledAndVisible = e.project?.basePath != null
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val base = project.basePath ?: return
        FileDocumentManager.getInstance().saveAllDocuments()
        GxCli.generate(project, base, listOf("./...")) { ok, out ->
            if (ok) {
                GxNotifications.notify(project, "gx generate ./... succeeded", base, NotificationType.INFORMATION)
            } else {
                GxNotifications.notify(project, "gx generate ./... failed", out, NotificationType.ERROR)
            }
        }
    }
}

/** GxCli runs the resolved `gx` binary as a background task and refreshes the VFS afterwards. */
internal object GxCli {

    /**
     * generate runs `gx generate <args>` in [dir] under a cancellable `Task.Backgroundable`, refreshes
     * [dir] recursively in the VFS, then calls [onDone] on the EDT with (success, combined output).
     * When `gx` is missing, posts an error balloon with an "Install gx" action instead.
     */
    fun generate(project: Project, dir: String, args: List<String>, onDone: (Boolean, String) -> Unit) {
        val title = "gx generate ${args.joinToString(" ")}"
        ProgressManager.getInstance().run(object : Task.Backgroundable(project, title, true) {
            private var output: ProcessOutput? = null
            private var missing = false
            private var error: String? = null

            override fun run(indicator: ProgressIndicator) {
                indicator.isIndeterminate = true
                indicator.text = "$title  ($dir)"
                val gx = GxSettings.getInstance(project).resolveGxBinary()
                if (gx == null) {
                    missing = true
                    return
                }
                val cmd = GeneralCommandLine(listOf(gx, "generate") + args)
                    .withWorkDirectory(dir)
                    .withParentEnvironmentType(GeneralCommandLine.ParentEnvironmentType.CONSOLE)
                    .withCharset(StandardCharsets.UTF_8)
                output = CapturingProcessHandler(cmd).runProcessWithProgressIndicator(indicator)
                LocalFileSystem.getInstance().refreshIoFiles(listOf(File(dir)), true, true, null)
            }

            override fun onThrowable(e: Throwable) {
                error = e.message ?: e.toString()
                onDone(false, error!!)
            }

            override fun onSuccess() {
                if (missing) {
                    GxNotifications.notify(
                        project,
                        "gx binary not found",
                        "Install it with go install ${GxInstaller.GX_INSTALL_PKG}, or set its path in Settings | Languages & Frameworks | gx.",
                        NotificationType.ERROR,
                    ) { n ->
                        n.addAction(NotificationAction.createSimpleExpiring("Install gx (go install)") { GxInstaller.install(project) })
                    }
                    return
                }
                val out = output ?: return onDone(false, "gx did not run")
                val text = listOf(out.stdout, out.stderr).filter { it.isNotBlank() }.joinToString("\n").trim()
                when {
                    out.isCancelled -> onDone(false, "cancelled")
                    out.exitCode != 0 -> onDone(false, "exit ${out.exitCode}\n${text.takeLast(4000)}")
                    else -> onDone(true, text)
                }
            }
        })
    }
}
