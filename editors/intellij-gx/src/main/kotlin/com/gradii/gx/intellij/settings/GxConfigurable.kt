// New code: Settings -> Languages & Frameworks -> gx (Swing FormBuilder UI over GxSettings.State).

// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION")

package com.gradii.gx.intellij.settings

import com.gradii.gx.intellij.lsp.GxLspServerSupportProvider
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.application.ModalityState
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory
import com.intellij.openapi.options.Configurable
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.TextFieldWithBrowseButton
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.ui.EditorNotifications
import com.intellij.ui.components.JBCheckBox
import com.intellij.ui.components.JBLabel
import com.intellij.ui.components.JBTextField
import com.intellij.util.ui.FormBuilder
import com.intellij.util.ui.UIUtil
import javax.swing.JComponent
import javax.swing.JPanel

/**
 * GxConfigurable edits every [GxSettings.State] field. `apply()` persists the state, refreshes the
 * "gx binary not found" editor banners, and restarts the `gx lsp` server.
 */
class GxConfigurable(private val project: Project) : Configurable {

    private var panel: JPanel? = null
    private val gxPathField = TextFieldWithBrowseButton()
    private val goplsPathField = TextFieldWithBrowseButton()
    private val logFileField = TextFieldWithBrowseButton()
    private val extraArgsField = JBTextField()
    private val generateOnSaveBox = JBCheckBox("Regenerate <stem>_gx.go on save (--generate-on-save)")
    private val inlayHintsBox = JBCheckBox("Show inlay hints in .gx files")
    private val autoCloseTagsBox = JBCheckBox("Auto-insert </Tag> after typing > in .gx markup")
    private val detectedLabel = JBLabel().apply { componentStyle = UIUtil.ComponentStyle.SMALL }

    init {
        // The fields outlive createComponent()/disposeUIResources() cycles, so their browse
        // listeners are registered exactly once here (not per createComponent call).
        gxPathField.addBrowseFolderListener(
            project,
            FileChooserDescriptorFactory.createSingleFileNoJarsDescriptor().withTitle("Select gx Executable"),
        )
        goplsPathField.addBrowseFolderListener(
            project,
            FileChooserDescriptorFactory.createSingleFileNoJarsDescriptor().withTitle("Select gopls Executable"),
        )
        logFileField.addBrowseFolderListener(
            project,
            FileChooserDescriptorFactory.createSingleFileNoJarsDescriptor().withTitle("Select gx lsp Log File"),
        )
        extraArgsField.emptyText.text = "e.g. --no-vet"
    }

    override fun getDisplayName(): String = "gx"

    override fun createComponent(): JComponent {
        panel?.let { return it }

        val p = FormBuilder.createFormBuilder()
            .addLabeledComponent("gx executable:", gxPathField)
            .addTooltip("Bare name or absolute path. Searched on PATH, \$GOBIN, \$(go env GOPATH)/bin, ~/go/bin, <project>/bin/gx.")
            .addComponentToRightColumn(detectedLabel)
            .addLabeledComponent("gopls executable:", goplsPathField)
            .addTooltip("Used by gx lsp for Go expression intelligence; \"off\" disables the gopls sidecar.")
            .addSeparator()
            .addComponent(generateOnSaveBox)
            .addComponent(inlayHintsBox)
            .addComponent(autoCloseTagsBox)
            .addSeparator()
            .addLabeledComponent("Server log file:", logFileField)
            .addTooltip("Optional: gx lsp appends trace logs here (--log=<path>).")
            .addLabeledComponent("Extra gx lsp arguments:", extraArgsField)
            .addTooltip("Appended to: gx lsp --stdio --gopls=<gopls> --generate-on-save=<bool> [--log=<path>]")
            .addComponentFillVertically(JPanel(), 0)
            .panel
        panel = p
        reset()
        return p
    }

    private fun uiState(): GxSettings.State = GxSettings.State(
        gxPath = gxPathField.text.trim(),
        goplsPath = goplsPathField.text.trim(),
        generateOnSave = generateOnSaveBox.isSelected,
        inlayHintsEnabled = inlayHintsBox.isSelected,
        autoCloseTags = autoCloseTagsBox.isSelected,
        logFile = logFileField.text.trim(),
        extraArgs = extraArgsField.text.trim(),
    )

    override fun isModified(): Boolean = uiState() != GxSettings.getInstance(project).state

    override fun apply() {
        val settings = GxSettings.getInstance(project)
        val s = uiState()
        settings.update(
            s.copy(
                gxPath = s.gxPath.ifBlank { "gx" },
                goplsPath = s.goplsPath.ifBlank { "gopls" },
            ),
        )
        EditorNotifications.getInstance(project).updateAllNotifications()
        LspServerManager.getInstance(project).stopAndRestartIfNeeded(GxLspServerSupportProvider::class.java)
        refreshDetected()
    }

    override fun reset() {
        val s = GxSettings.getInstance(project).state
        gxPathField.text = s.gxPath
        goplsPathField.text = s.goplsPath
        generateOnSaveBox.isSelected = s.generateOnSave
        inlayHintsBox.isSelected = s.inlayHintsEnabled
        autoCloseTagsBox.isSelected = s.autoCloseTags
        logFileField.text = s.logFile
        extraArgsField.text = s.extraArgs
        refreshDetected()
    }

    /** refreshDetected resolves the effective gx binary off the EDT and shows it under the path field. */
    private fun refreshDetected() {
        detectedLabel.text = "Detecting gx…"
        val explicit = gxPathField.text.trim().ifBlank { "gx" }
        val base = project.basePath
        ApplicationManager.getApplication().executeOnPooledThread {
            val found = runCatching { GxPaths.resolveGxBinary(explicit, base) }.getOrNull()
            ApplicationManager.getApplication().invokeLater({
                detectedLabel.text = if (found != null) "Detected: $found" else "gx binary not found"
            }, ModalityState.any())
        }
    }

    override fun disposeUIResources() {
        panel = null
    }
}
