// New code: "gx binary not found" editor banner + `go install` installer (mirrors
// editors/vscode-gx/src/extension.ts promptMissingGx/installGx).

package com.gradii.gx.intellij.lsp

import com.gradii.gx.intellij.settings.GxConfigurable
import com.gradii.gx.intellij.settings.GxSettings
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.execution.process.CapturingProcessHandler
import com.intellij.notification.Notification
import com.intellij.notification.NotificationGroupManager
import com.intellij.notification.NotificationType
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.fileEditor.FileEditor
import com.intellij.openapi.options.ShowSettingsUtil
import com.intellij.openapi.progress.ProgressIndicator
import com.intellij.openapi.progress.ProgressManager
import com.intellij.openapi.progress.Task
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.text.StringUtil
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.ui.EditorNotificationPanel
import com.intellij.ui.EditorNotificationProvider
import com.intellij.ui.EditorNotifications
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicBoolean
import java.util.function.Function
import javax.swing.JComponent

/**
 * GxMissingBinaryNotificationProvider shows an inline banner on `.gx` editors when no `gx` binary
 * resolves, offering `go install` or the gx settings page.
 */
class GxMissingBinaryNotificationProvider : EditorNotificationProvider, DumbAware {

    override fun collectNotificationData(
        project: Project,
        file: VirtualFile,
    ): Function<in FileEditor, out JComponent?>? {
        if (file.extension != "gx") return null
        // Called on a background thread by EditorNotifications, so the (cached) PATH probe is fine here.
        if (GxSettings.getInstance(project).resolveGxBinary() != null) return null
        return Function { fileEditor -> createPanel(project, fileEditor) }
    }

    private fun createPanel(project: Project, fileEditor: FileEditor): EditorNotificationPanel =
        EditorNotificationPanel(fileEditor, EditorNotificationPanel.Status.Warning).apply {
            text = if (GxInstaller.isRunning) "gx language server binary not found (installing…)"
            else "gx language server binary not found"
            createActionLabel("Install gx (go install)") { GxInstaller.install(project) }
            createActionLabel("Configure gx Settings") {
                ShowSettingsUtil.getInstance().showSettingsDialog(project, GxConfigurable::class.java)
            }
        }
}

/** GxInstaller runs `CGO_ENABLED=0 go install github.com/gradii/gx/cmd/gx@latest` in the background. */
internal object GxInstaller {
    const val GX_INSTALL_PKG = "github.com/gradii/gx/cmd/gx@latest"

    private val running = AtomicBoolean(false)

    val isRunning: Boolean get() = running.get()

    fun install(project: Project) {
        if (!running.compareAndSet(false, true)) {
            GxNotifications.notify(project, "gx", "go install $GX_INSTALL_PKG is already running.", NotificationType.INFORMATION)
            return
        }
        ProgressManager.getInstance().run(object : Task.Backgroundable(project, "Installing gx (go install)", true) {
            private var installed: String? = null
            private var failure: String? = null

            override fun run(indicator: ProgressIndicator) {
                indicator.isIndeterminate = true
                indicator.text = "go install $GX_INSTALL_PKG"
                val go = GxPaths.resolveGoBinary()
                if (go == null) {
                    failure = "The Go toolchain is required to install gx (https://go.dev/dl/)."
                    return
                }
                val cmd = GeneralCommandLine(go, "install", GX_INSTALL_PKG)
                    .withWorkDirectory(project.basePath ?: System.getProperty("user.home"))
                    .withParentEnvironmentType(GeneralCommandLine.ParentEnvironmentType.CONSOLE)
                    .withEnvironment("CGO_ENABLED", "0")
                    .withCharset(StandardCharsets.UTF_8)
                val out = CapturingProcessHandler(cmd).runProcessWithProgressIndicator(indicator)
                when {
                    out.isCancelled -> failure = "go install was cancelled."
                    out.exitCode != 0 -> failure = "go install failed (exit ${out.exitCode}):\n" +
                        (out.stderr.ifBlank { out.stdout }).trim().takeLast(2000)
                    else -> {
                        val settings = GxSettings.getInstance(project)
                        settings.invalidateBinaryCache()
                        installed = settings.resolveGxBinary()
                        if (installed == null) {
                            failure = "go install succeeded, but gx is still not on PATH / \$GOBIN / \$(go env GOPATH)/bin. " +
                                "Set the gx executable in Settings | Languages & Frameworks | gx."
                        }
                    }
                }
            }

            override fun onThrowable(error: Throwable) {
                failure = error.message ?: error.toString()
                reportFailure()
            }

            override fun onSuccess() {
                if (installed != null) {
                    GxNotifications.notify(project, "gx installed", installed!!, NotificationType.INFORMATION)
                    GxLspServerSupportProvider.restart(project)
                } else {
                    reportFailure()
                }
            }

            override fun onFinished() {
                running.set(false)
            }

            private fun reportFailure() {
                GxNotifications.notify(project, "gx install failed", failure ?: "unknown error", NotificationType.ERROR)
                if (!project.isDisposed) {
                    EditorNotifications.getInstance(project).updateAllNotifications()
                }
            }
        })
    }
}

/** GxNotifications posts balloons in the `gx` notification group (registered in plugin.xml); content is plain text. */
internal object GxNotifications {
    const val GROUP_ID = "gx"

    fun notify(
        project: Project?,
        title: String,
        content: String,
        type: NotificationType,
        configure: (Notification) -> Unit = {},
    ): Notification {
        val group = runCatching { NotificationGroupManager.getInstance().getNotificationGroup(GROUP_ID) }.getOrNull()
        val html = StringUtil.escapeXmlEntities(content).replace("\n", "<br>")
        val n = group?.createNotification(title, html, type) ?: Notification(GROUP_ID, title, html, type)
        configure(n)
        ApplicationManager.getApplication().invokeLater {
            if (project == null || !project.isDisposed) n.notify(project)
        }
        return n
    }
}
