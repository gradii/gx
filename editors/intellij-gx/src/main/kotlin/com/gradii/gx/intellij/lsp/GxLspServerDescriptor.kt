// New code: `gx lsp --stdio` process descriptor. Command line and initializationOptions mirror
// editors/vscode-gx/src/extension.ts doStartServer and compiler/lsp/server.go applySettings.

// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION", "OVERRIDE_DEPRECATION")

package com.gradii.gx.intellij.lsp

import com.gradii.gx.intellij.settings.GxSettings
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.execution.ExecutionException
import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.platform.lsp.api.ProjectWideLspServerDescriptor
import com.intellij.platform.lsp.api.customization.LspFormattingSupport
import com.intellij.util.execution.ParametersListUtil
import java.nio.charset.StandardCharsets

/** GxLspServerDescriptor describes the single project-wide `gx lsp` server for `.gx` files. */
class GxLspServerDescriptor(project: Project) : ProjectWideLspServerDescriptor(project, "gx") {

    private val settings: GxSettings get() = GxSettings.getInstance(project)

    override fun isSupportedFile(file: VirtualFile): Boolean = file.extension == "gx"

    override fun getLanguageId(file: VirtualFile): String = "gx"

    @Throws(ExecutionException::class)
    override fun createCommandLine(): GeneralCommandLine {
        val state = settings.state
        val gx = GxPaths.resolveGxBinary(state.gxPath.ifBlank { "gx" }, project.basePath)
            ?: throw ExecutionException(
                "gx language server binary not found (gx path: '${state.gxPath}'). " +
                    "Install it with `go install github.com/gradii/gx/cmd/gx@latest` or set Settings | Languages & Frameworks | gx.",
            )
        val gopls = GxPaths.resolveGoplsBinary(state.goplsPath) ?: state.goplsPath.ifBlank { "gopls" }
        val args = mutableListOf(
            "lsp",
            "--stdio",
            "--gopls=$gopls",
            "--generate-on-save=${state.generateOnSave}",
        )
        if (state.logFile.isNotBlank()) {
            args += "--log=${GxPaths.expandHome(state.logFile.trim())}"
        }
        if (state.extraArgs.isNotBlank()) {
            args += ParametersListUtil.parse(state.extraArgs).filter { it.isNotBlank() }
        }
        return GeneralCommandLine(listOf(gx) + args)
            .withWorkDirectory(project.basePath)
            .withParentEnvironmentType(GeneralCommandLine.ParentEnvironmentType.CONSOLE)
            .withCharset(StandardCharsets.UTF_8)
    }

    /** Matches compiler/lsp/server.go `settings`: {generateOnSave: bool, inlayHints: {enabled: bool}}. */
    override fun createInitializationOptions(): Any = mapOf(
        "generateOnSave" to settings.state.generateOnSave,
        "inlayHints" to mapOf("enabled" to settings.state.inlayHintsEnabled),
    )

    /** `Reformat Code` (Cmd+Opt+L) on `.gx` goes exclusively to the server's `gx fmt` formatter. */
    override val lspFormattingSupport: LspFormattingSupport
        get() = GxFormattingSupport

    override val lspGoToDefinitionSupport: Boolean
        get() = true

    override val lspHoverSupport: Boolean
        get() = true

    private object GxFormattingSupport : LspFormattingSupport() {
        override fun shouldFormatThisFileExclusivelyByServer(
            file: VirtualFile,
            ideCanFormatThisFileItself: Boolean,
            serverExplicitlyWantsToFormatThisFile: Boolean,
        ): Boolean = file.extension == "gx"
    }
}
