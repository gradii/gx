// New code: headless IntelliJ Platform integration tests for the gx plugin's settings, settings UI,
// missing-binary banner, `gx lsp --stdio` descriptor (contract + live JSON-RPC E2E against a real
// `gx` binary), LspServerManager wiring, the save -> VFS refresh listener and the companion actions.

// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION")

package com.gradii.gx.intellij

import com.google.gson.Gson
import com.google.gson.JsonArray
import com.google.gson.JsonElement
import com.google.gson.JsonNull
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import com.gradii.gx.intellij.actions.GxOpenCompanionGoAction
import com.gradii.gx.intellij.actions.GxOpenGeneratedGoAction
import com.gradii.gx.intellij.actions.GxRestartLspAction
import com.gradii.gx.intellij.lsp.GxLspServerDescriptor
import com.gradii.gx.intellij.lsp.GxLspServerSupportProvider
import com.gradii.gx.intellij.lsp.GxMissingBinaryNotificationProvider
import com.gradii.gx.intellij.lsp.GxSaveVfsRefreshListener
import com.gradii.gx.intellij.settings.GxConfigurable
import com.gradii.gx.intellij.settings.GxSettings
import com.gradii.gx.intellij.util.GxPaths
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.impl.SimpleDataContext
import com.intellij.openapi.components.State
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.ui.TestDialog
import com.intellij.openapi.ui.TestDialogManager
import com.intellij.openapi.ui.TextFieldWithBrowseButton
import com.intellij.openapi.util.io.FileUtil
import com.intellij.openapi.vfs.VfsUtilCore
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.vfs.newvfs.impl.VfsRootAccess
import com.intellij.platform.lsp.api.LspServerDescriptor
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.platform.lsp.api.LspServerState
import com.intellij.platform.lsp.api.LspServerSupportProvider
import com.intellij.testFramework.PlatformTestUtil
import com.intellij.testFramework.TestActionEvent
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.testFramework.fixtures.TempDirTestFixture
import com.intellij.testFramework.fixtures.impl.TempDirTestFixtureImpl
import com.intellij.ui.EditorNotificationPanel
import com.intellij.ui.components.JBCheckBox
import com.intellij.ui.components.JBTextField
import com.intellij.util.ui.UIUtil
import com.intellij.util.xmlb.XmlSerializer
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.InputStream
import java.nio.charset.StandardCharsets
import java.util.UUID
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/**
 * GxLspAndActionsTest drives the plugin's non-lexer surface inside a headless light project.
 * Files live on the real local file system ([TempDirTestFixtureImpl]) because the companion
 * actions and the save listener resolve siblings through [com.intellij.openapi.vfs.LocalFileSystem].
 *
 * Every test starts with `gxPath` set to a name that cannot resolve, so opening `.gx` files never
 * auto-starts a `gx lsp` process unless a test explicitly configures the real binary.
 */
class GxLspAndActionsTest : BasePlatformTestCase() {

    private var savedDialog: TestDialog? = null

    override fun createTempDirTestFixture(): TempDirTestFixture = TempDirTestFixtureImpl()

    override fun setUp() {
        super.setUp()
        savedDialog = TestDialogManager.setTestDialog(TestDialog.DEFAULT)
        settings().update(GxSettings.State(gxPath = MISSING_BARE))
    }

    override fun tearDown() {
        try {
            runCatching { stopGxServers() }
            savedDialog?.let { TestDialogManager.setTestDialog(it) }
            settings().update(GxSettings.State())
        } catch (t: Throwable) {
            addSuppressedException(t)
        } finally {
            super.tearDown()
        }
    }

    // ---------------------------------------------------------------------------------------------
    // 1. GxSettings persistence & binary cache

    fun testSettingsStateAnnotationAndXmlRoundTrip() {
        val ann = GxSettings::class.java.getAnnotation(State::class.java)
        assertNotNull("GxSettings must be a @State component", ann)
        assertEquals("GxSettings", ann.name)
        assertEquals("gx.xml", ann.storages.single().value)

        val defaults = GxSettings.State()
        assertEquals("gx", defaults.gxPath)
        assertEquals("gopls", defaults.goplsPath)
        assertTrue(defaults.generateOnSave)
        assertTrue(defaults.inlayHintsEnabled)
        assertTrue(defaults.autoCloseTags)
        assertEquals("", defaults.logFile)
        assertEquals("", defaults.extraArgs)

        val custom = GxSettings.State(
            gxPath = "/opt/gx/bin/gx",
            goplsPath = "off",
            generateOnSave = false,
            inlayHintsEnabled = false,
            autoCloseTags = false,
            logFile = "~/gx-lsp.log",
            extraArgs = "--no-vet \"--clientProcessId=7\"",
        )
        val s = settings()
        s.loadState(custom)
        val element = XmlSerializer.serialize(s.state)
        val xml = com.intellij.openapi.util.JDOMUtil.write(element)
        for (needle in listOf("/opt/gx/bin/gx", "off", "~/gx-lsp.log", "--no-vet")) {
            assertTrue("serialized XML misses $needle: $xml", xml.contains(needle))
        }

        // Back to defaults, then restore from XML exactly like the platform does on project open.
        s.loadState(GxSettings.State())
        assertEquals(GxSettings.State(), s.state)
        s.loadState(XmlSerializer.deserialize(element, GxSettings.State::class.java))
        assertEquals(custom, s.state)

        // update() copies, so later mutation of the caller's bean does not leak into the settings.
        val bean = custom.copy(gxPath = "/x/gx")
        s.update(bean)
        bean.gxPath = "/mutated"
        assertEquals("/x/gx", s.state.gxPath)
    }

    fun testResolveGxBinaryCachingAndInvalidation() {
        val dir = tempIoDir("gx-cache")
        val a = executableScript(File(dir, "gx-a"))
        val b = executableScript(File(dir, "gx-b"))
        val s = settings()

        s.update(GxSettings.State(gxPath = a.path))
        assertNull("update() must drop the cache", s.cachedGxBinary())
        assertEquals(a.path, s.resolveGxBinary())
        assertEquals(GxSettings.Resolution(a.path), s.cachedGxBinary())
        assertEquals(a.path, s.resolveGxBinary())

        // The cache key includes gxPath: mutating the live state bean misses the cache.
        s.state.gxPath = b.path
        assertNull(s.cachedGxBinary())
        assertEquals(b.path, s.resolveGxBinary())
        assertEquals(GxSettings.Resolution(b.path), s.cachedGxBinary())

        // A cached path that stops being executable is not served from the cache.
        assertTrue(b.setExecutable(false))
        assertNull(s.cachedGxBinary())
        assertNull("a non-executable explicit path is unresolved", s.resolveGxBinary())
        assertEquals(GxSettings.Resolution(null), s.cachedGxBinary())
        assertTrue(b.setExecutable(true))
        assertNull("negative result is cached until invalidated", s.cachedGxBinary()?.path)
        s.invalidateBinaryCache()
        assertEquals(b.path, s.resolveGxBinary())
        assertEquals(GxSettings.Resolution(b.path), s.cachedGxBinary())

        s.invalidateBinaryCache()
        assertNull(s.cachedGxBinary())
        assertEquals(b.path, s.resolveGxBinary())
        s.loadState(s.state.copy())
        assertNull("loadState() must drop the cache", s.cachedGxBinary())

        // Negative lookups are cached (TTL) and also dropped by invalidateBinaryCache().
        s.update(GxSettings.State(gxPath = MISSING_BARE))
        assertNull(s.resolveGxBinary())
        assertEquals(GxSettings.Resolution(null), s.cachedGxBinary())
        s.invalidateBinaryCache()
        assertNull(s.cachedGxBinary())
    }

    // ---------------------------------------------------------------------------------------------
    // 2. GxConfigurable Swing form lifecycle

    fun testConfigurableLifecycle() {
        val s = settings()
        s.update(GxSettings.State(gxPath = MISSING_BARE, goplsPath = "off", logFile = "/tmp/gx.log", extraArgs = "--no-vet"))
        val c = GxConfigurable(project)
        assertEquals("gx", c.displayName)
        val panel = c.createComponent()
        assertSame("createComponent() is idempotent until disposeUIResources()", panel, c.createComponent())
        assertFalse("freshly reset form must not be modified", c.isModified)

        val paths = UIUtil.findComponentsOfType(panel, TextFieldWithBrowseButton::class.java)
        assertEquals(3, paths.size)
        val (gxField, goplsField, logField) = paths
        assertEquals(MISSING_BARE, gxField.text)
        assertEquals("off", goplsField.text)
        assertEquals("/tmp/gx.log", logField.text)
        val extraField = UIUtil.findComponentsOfType(panel, JBTextField::class.java)
            .single { f -> paths.none { SwingAncestor.isAncestor(it, f) } }
        assertEquals("--no-vet", extraField.text)
        val boxes = UIUtil.findComponentsOfType(panel, JBCheckBox::class.java)
        val onSave = boxes.single { it.text.contains("--generate-on-save") }
        val inlay = boxes.single { it.text.contains("inlay hints") }
        val autoClose = boxes.single { it.text.contains("Auto-insert") }
        assertTrue(onSave.isSelected && inlay.isSelected && autoClose.isSelected)

        // Edit -> modified -> apply persists every field (blank paths fall back to defaults).
        inlay.isSelected = false
        assertTrue(c.isModified)
        onSave.isSelected = false
        autoClose.isSelected = false
        gxField.text = "  "
        goplsField.text = ""
        logField.text = " /tmp/other.log "
        extraField.text = " --no-vet --clientProcessId=1 "
        c.apply()
        assertEquals(
            GxSettings.State(
                gxPath = "gx",
                goplsPath = "gopls",
                generateOnSave = false,
                inlayHintsEnabled = false,
                autoCloseTags = false,
                logFile = "/tmp/other.log",
                extraArgs = "--no-vet --clientProcessId=1",
            ),
            s.state,
        )
        // The blank gx/gopls fields still differ from the persisted defaults until reset().
        assertTrue(c.isModified)
        c.reset()
        assertEquals("gx", gxField.text)
        assertEquals("gopls", goplsField.text)
        assertFalse(c.isModified)

        // reset() discards unsaved edits.
        inlay.isSelected = true
        assertTrue(c.isModified)
        c.reset()
        assertFalse(inlay.isSelected)
        assertFalse(c.isModified)

        // External settings change -> form is modified relative to it until reset().
        s.update(s.state.copy(goplsPath = "off"))
        assertTrue(c.isModified)
        c.reset()
        assertFalse(c.isModified)

        c.disposeUIResources()
        val again = c.createComponent()
        assertNotSame(panel, again)
        assertFalse(c.isModified)
        c.disposeUIResources()
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
    }

    // ---------------------------------------------------------------------------------------------
    // 3. GxMissingBinaryNotificationProvider

    fun testMissingBinaryBanner() {
        val gx = myFixture.tempDirFixture.createFile("banner/view.gx", "package hud\n\ncomponent View() {\n\t<VBox />\n}\n")
        val go = myFixture.tempDirFixture.createFile("banner/view.go", "package hud\n")
        myFixture.openFileInEditor(gx)
        val editor = FileEditorManager.getInstance(project).getSelectedEditor(gx)
        assertNotNull(editor)
        val provider = GxMissingBinaryNotificationProvider()
        val s = settings()

        // A bare tool name that resolves nowhere -> banner.
        s.update(GxSettings.State(gxPath = MISSING_BARE))
        val fn = provider.collectNotificationData(project, gx)
        assertNotNull("missing gx must produce a banner", fn)
        val panel = fn!!.apply(editor!!)
        assertTrue(panel is EditorNotificationPanel)
        val text = (panel as EditorNotificationPanel).text
        assertTrue("banner text should mention gx: $text", text.contains("gx"))
        assertTrue(text.contains("not found"))
        assertNull(".go files never get the banner", provider.collectNotificationData(project, go))

        // A missing explicit *path* is unresolved even when another `gx` is installed on PATH /
        // ~/go/bin (VS Code parity) -> banner, and the descriptor refuses to launch a different binary.
        s.update(GxSettings.State(gxPath = "/nonexistent/gx-missing-bin"))
        s.invalidateBinaryCache()
        val viaPath = provider.collectNotificationData(project, gx)
        assertNotNull("explicit missing gx path must produce a banner", viaPath)
        assertTrue((viaPath!!.apply(editor) as EditorNotificationPanel).text.contains("gx"))
        assertNull(s.resolveGxBinary())
        assertNull(provider.collectNotificationData(project, go))
        val launch = runCatching { GxLspServerDescriptor(project).createCommandLine() }.exceptionOrNull()
        assertTrue("expected ExecutionException, got $launch", launch is com.intellij.execution.ExecutionException)
        assertTrue(launch!!.message!!.contains("/nonexistent/gx-missing-bin"))

        // A real executable -> no (false) warning.
        val exe = executableScript(File(tempIoDir("gx-banner"), "gx"))
        s.update(GxSettings.State(gxPath = exe.path))
        s.invalidateBinaryCache()
        assertNull(provider.collectNotificationData(project, gx))
        assertNull(provider.collectNotificationData(project, go))

        // Back to missing (cache invalidated) -> the banner returns.
        s.update(GxSettings.State(gxPath = MISSING_BARE))
        assertNotNull(provider.collectNotificationData(project, gx))
    }

    // ---------------------------------------------------------------------------------------------
    // 4. GxLspServerDescriptor contract

    fun testLspServerDescriptorContract() {
        val gxBin = realGxBinary()
        val gxFile = myFixture.tempDirFixture.createFile("desc/card.gx", CARD_GX)
        val goFile = myFixture.tempDirFixture.createFile("desc/card.go", CARD_GO)
        val genFile = myFixture.tempDirFixture.createFile("desc/card_gx.go", "package ui\n")
        val logDir = tempIoDir("gx-desc-log")
        val s = settings()
        s.update(
            GxSettings.State(
                gxPath = gxBin,
                goplsPath = "off",
                generateOnSave = false,
                inlayHintsEnabled = false,
                logFile = File(logDir, "lsp.log").path,
                extraArgs = "--no-vet \"--clientProcessId=4242\"",
            ),
        )
        val desc = GxLspServerDescriptor(project)
        assertTrue(desc.isSupportedFile(gxFile))
        assertFalse(desc.isSupportedFile(goFile))
        assertFalse(desc.isSupportedFile(genFile))
        assertEquals("gx", desc.getLanguageId(gxFile))
        assertTrue(desc.lspFormattingSupport.shouldFormatThisFileExclusivelyByServer(gxFile, false, false))
        assertTrue(desc.lspFormattingSupport.shouldFormatThisFileExclusivelyByServer(gxFile, true, false))
        assertFalse(desc.lspFormattingSupport.shouldFormatThisFileExclusivelyByServer(goFile, true, true))
        assertTrue(desc.lspGoToDefinitionSupport)
        assertTrue(desc.lspHoverSupport)

        val cmd = desc.createCommandLine()
        assertEquals(gxBin, cmd.exePath)
        assertEquals(
            listOf(
                "lsp",
                "--stdio",
                "--gopls=off",
                "--generate-on-save=false",
                "--log=${File(logDir, "lsp.log").path}",
                "--no-vet",
                "--clientProcessId=4242",
            ),
            cmd.parametersList.list,
        )
        assertEquals(project.basePath, cmd.workDirectory?.path)
        assertEquals(StandardCharsets.UTF_8, cmd.charset)
        assertEquals(mapOf("generateOnSave" to false, "inlayHints" to mapOf("enabled" to false)), desc.createInitializationOptions())

        // Defaults: gopls resolved like VS Code (absolute path when installed), no --log, no extras.
        s.update(GxSettings.State(gxPath = gxBin))
        val defaults = desc.createCommandLine().parametersList.list
        val gopls = GxPaths.resolveGoplsBinary("gopls") ?: "gopls"
        assertEquals(listOf("lsp", "--stdio", "--gopls=$gopls", "--generate-on-save=true"), defaults)
        assertEquals(mapOf("generateOnSave" to true, "inlayHints" to mapOf("enabled" to true)), desc.createInitializationOptions())

        // `~` in the log path is expanded.
        s.update(GxSettings.State(gxPath = gxBin, logFile = "~/gx-lsp-test.log"))
        assertTrue(desc.createCommandLine().parametersList.list.contains("--log=${System.getProperty("user.home")}/gx-lsp-test.log"))

        // No binary -> ExecutionException with an install hint (the LSP framework reports it).
        s.update(GxSettings.State(gxPath = MISSING_BARE))
        val ex = runCatching { desc.createCommandLine() }.exceptionOrNull()
        assertTrue("expected ExecutionException, got $ex", ex is com.intellij.execution.ExecutionException)
        assertTrue(ex!!.message!!.contains("go install github.com/gradii/gx/cmd/gx@latest"))
    }

    // ---------------------------------------------------------------------------------------------
    // 4b. Live `gx lsp --stdio` over the exact GeneralCommandLine of GxLspServerDescriptor

    fun testLiveGxLspOverDescriptorCommandLine() {
        val root = lspFixtureRoot("gx-lsp-e2e")
        val ui = File(root, "ui").apply { mkdirs() }
        val bad = File(root, "bad").apply { mkdirs() }
        val cardGx = File(ui, "card.gx").apply { writeText(CARD_GX) }
        val cardGo = File(ui, "card.go").apply { writeText(CARD_GO) }
        val badGx = File(bad, "bad.gx").apply { writeText(BAD_GX_UNFORMATTED) }
        val generated = File(ui, "card_gx.go")
        val log = File(root, "gx-lsp.log")

        settings().update(
            GxSettings.State(
                gxPath = realGxBinary(),
                goplsPath = "off",
                generateOnSave = true,
                inlayHintsEnabled = true,
                logFile = log.path,
                extraArgs = "--no-vet --clientProcessId=4242",
            ),
        )
        val desc = GxLspServerDescriptor(project)
        val cmd = desc.createCommandLine()
        val params = cmd.parametersList.list
        assertEquals("descriptor must launch the configured gx", realGxBinary(), cmd.exePath)
        assertEquals(listOf("lsp", "--stdio", "--gopls=off", "--generate-on-save=true"), params.take(4))
        assertTrue(params.containsAll(listOf("--log=${log.path}", "--no-vet", "--clientProcessId=4242")))
        if (cmd.workDirectory?.isDirectory != true) {
            // Light test projects may not have an on-disk base dir; the real IDE always does.
            cmd.withWorkDirectory(root)
        }

        LspJsonRpcClient(cmd.createProcess()).use { rpc ->
            val init = rpc.request(
                "initialize",
                mapOf(
                    "processId" to ProcessHandle.current().pid(),
                    "rootUri" to uri(root),
                    "capabilities" to mapOf(
                        "textDocument" to mapOf(
                            "synchronization" to mapOf("didSave" to true),
                            "completion" to mapOf("completionItem" to mapOf("snippetSupport" to true)),
                            "hover" to mapOf("contentFormat" to listOf("markdown", "plaintext")),
                            "publishDiagnostics" to mapOf("relatedInformation" to true),
                        ),
                    ),
                    "initializationOptions" to desc.createInitializationOptions(),
                ),
            ).asJsonObject
            val caps = init.getAsJsonObject("capabilities")
            for (k in listOf("completionProvider", "hoverProvider", "definitionProvider", "documentFormattingProvider", "codeActionProvider", "inlayHintProvider")) {
                assertTrue("missing capability $k in $caps", caps.has(k))
            }
            assertEquals("gx-lsp", init.getAsJsonObject("serverInfo").get("name").asString)
            assertTrue(caps.getAsJsonObject("textDocumentSync").has("save"))
            rpc.notify("initialized", emptyMap<String, Any>())

            val cardUri = uri(cardGx)
            val badUri = uri(badGx)
            rpc.didOpen(uri(cardGo), "go", CARD_GO)
            rpc.didOpen(cardUri, desc.getLanguageId(myFixture.tempDirFixture.createFile("lang/x.gx", "")), CARD_GX)
            rpc.didOpen(badUri, "gx", BAD_GX_UNFORMATTED)

            // completion: `<` tag names (native widgets + sibling components).
            val withLt = CARD_GX.replace("<Badge />", "<Badge />\n\t\t<")
            rpc.didChange(cardUri, 2, withLt)
            val completion = rpc.request("textDocument/completion", posParams(cardUri, withLt, "<Badge />\n\t\t<", false))
            val labels = completionLabels(completion)
            assertTrue("tag completion labels: $labels", labels.containsAll(listOf("VBox", "Label", "Badge")))
            rpc.didChange(cardUri, 3, CARD_GX)

            // hover: native widget docs.
            val hover = rpc.request("textDocument/hover", posParams(cardUri, CARD_GX, "<Label", false, back = 2))
            assertTrue("hover result: $hover", hover.isJsonObject)
            val hoverText = hover.asJsonObject.getAsJsonObject("contents").get("value").asString
            assertTrue("hover markdown should mention Label: $hoverText", hoverText.contains("Label"))

            // definition: <Badge /> -> `component (u *Badge) Badge()` in the same file.
            val def = rpc.request("textDocument/definition", posParams(cardUri, CARD_GX, "<Badge", false, back = 2))
            val loc = (if (def.isJsonArray) def.asJsonArray.first() else def).asJsonObject
            assertTrue("definition uri: $loc", loc.get("uri").asString.endsWith("/ui/card.gx"))
            assertEquals(lineOf(CARD_GX, "component (u *Badge) Badge()"), loc.getAsJsonObject("range").getAsJsonObject("start").get("line").asInt)

            // diagnostics + codeAction quick fix on the `@Clik` typo.
            val diags = rpc.awaitDiagnostics(badUri, 30_000) { arr -> arr.any { it.asJsonObject.get("message").asString.contains("@Clik") } }
            val clik = diags.map { it.asJsonObject }.first { it.get("message").asString.contains("@Clik") }
            assertTrue("Levenshtein suggestion missing: $clik", clik.get("message").asString.contains("Click"))
            val actions = rpc.request(
                "textDocument/codeAction",
                mapOf(
                    "textDocument" to mapOf("uri" to badUri),
                    "range" to clik.get("range"),
                    "context" to mapOf("diagnostics" to listOf(clik), "only" to listOf("quickfix")),
                ),
            ).asJsonArray
            val fix = actions.map { it.asJsonObject }.firstOrNull { a ->
                a.getAsJsonObject("edit")?.getAsJsonObject("changes")?.getAsJsonArray(badUri)
                    ?.any { it.asJsonObject.get("newText").asString.endsWith("Click") } == true
            }
            assertNotNull("no @Click quick fix in $actions", fix)
            assertEquals("quickfix", fix!!.get("kind").asString)

            // formatting: `gx fmt` re-indents the space-indented buffer with tabs.
            val edits = rpc.request(
                "textDocument/formatting",
                mapOf("textDocument" to mapOf("uri" to badUri), "options" to mapOf("tabSize" to 4, "insertSpaces" to false)),
            ).asJsonArray
            assertEquals(1, edits.size())
            val formatted = edits[0].asJsonObject.get("newText").asString
            assertTrue("formatted text: $formatted", formatted.contains("\n\t<VBox>\n\t\t<Button"))
            assertFalse(formatted.contains("    <VBox>"))

            // didSave + --generate-on-save=true -> <stem>_gx.go written next to card.gx.
            assertFalse(generated.exists())
            rpc.notify("textDocument/didSave", mapOf("textDocument" to mapOf("uri" to cardUri)))
            assertTrue("card_gx.go was not generated on save", waitFor(30_000) { generated.isFile && generated.length() > 0 })
            val gen = generated.readText()
            assertTrue(gen.contains("package ui"))
            assertTrue(gen.contains("Card"))
            assertTrue(gen.contains("Badge"))

            assertEquals(JsonNull.INSTANCE, rpc.request("shutdown", null))
            rpc.notify("exit", null)
            assertTrue("gx lsp did not exit after shutdown+exit", rpc.process.waitFor(15, TimeUnit.SECONDS))
            assertEquals("gx lsp exit code (stderr: ${rpc.stderr})", 0, rpc.process.exitValue())
            assertTrue("server->client requests must have been answered: ${rpc.serverRequests}", rpc.errors.isEmpty())
        }
        assertTrue("--log=<path> must create the trace log", log.isFile)
    }

    fun testLiveGxLspGenerateOnSaveDisabled() {
        val root = lspFixtureRoot("gx-lsp-nogen")
        val ui = File(root, "ui").apply { mkdirs() }
        val cardGx = File(ui, "card.gx").apply { writeText(CARD_GX) }
        File(ui, "card.go").writeText(CARD_GO)
        val generated = File(ui, "card_gx.go")
        settings().update(GxSettings.State(gxPath = realGxBinary(), goplsPath = "off", generateOnSave = false))
        val desc = GxLspServerDescriptor(project)
        val cmd = desc.createCommandLine()
        assertTrue(cmd.parametersList.list.contains("--generate-on-save=false"))
        assertEquals(realGxBinary(), cmd.exePath)
        if (cmd.workDirectory?.isDirectory != true) cmd.withWorkDirectory(root)
        LspJsonRpcClient(cmd.createProcess()).use { rpc ->
            rpc.request("initialize", mapOf("processId" to null, "rootUri" to uri(root), "capabilities" to emptyMap<String, Any>(), "initializationOptions" to desc.createInitializationOptions()))
            rpc.notify("initialized", emptyMap<String, Any>())
            val cardUri = uri(cardGx)
            rpc.didOpen(cardUri, "gx", CARD_GX)
            rpc.notify("textDocument/didSave", mapOf("textDocument" to mapOf("uri" to cardUri)))
            // A request after didSave is answered only after the (synchronous) didSave handler ran.
            rpc.request("textDocument/hover", posParams(cardUri, CARD_GX, "<Label", false, back = 2))
            Thread.sleep(500)
            assertFalse("generate-on-save=false must not write card_gx.go", generated.exists())
            rpc.request("shutdown", null)
            rpc.notify("exit", null)
            assertTrue(rpc.process.waitFor(15, TimeUnit.SECONDS))
            assertEquals(0, rpc.process.exitValue())
        }
    }

    // ---------------------------------------------------------------------------------------------
    // 4c. GxLspServerSupportProvider + LspServerManager

    fun testSupportProviderFileOpenedAndLspServerManager() {
        val gxBin = realGxBinary()
        val dir = lspFixtureRoot("gx-lsp-manager")
        val ui = File(dir, "ui").apply { mkdirs() }
        File(ui, "card.gx").writeText(CARD_GX)
        File(ui, "card.go").writeText(CARD_GO)
        val gxFile = myFixture.tempDirFixture.createFile("mgr/card.gx", CARD_GX)
        val goFile = myFixture.tempDirFixture.createFile("mgr/card.go", CARD_GO)
        val provider = GxLspServerSupportProvider()
        val started = CopyOnWriteArrayList<LspServerDescriptor>()
        val starter = object : LspServerSupportProvider.LspServerStarter {
            override fun ensureServerStarted(descriptor: LspServerDescriptor) {
                started += descriptor
            }
        }
        val s = settings()

        // Missing binary (negative result cached): nothing is started.
        s.update(GxSettings.State(gxPath = MISSING_BARE))
        assertNull(s.resolveGxBinary())
        provider.fileOpened(project, gxFile, starter)
        assertTrue(started.isEmpty())

        // Real binary with a warm cache: the EDT path starts synchronously via the starter.
        s.update(GxSettings.State(gxPath = gxBin, goplsPath = "off"))
        assertEquals(gxBin, s.resolveGxBinary())
        provider.fileOpened(project, goFile, starter)
        assertTrue(".go files never start gx lsp", started.isEmpty())
        provider.fileOpened(project, gxFile, starter)
        assertEquals(1, started.size)
        assertTrue(started.single() is GxLspServerDescriptor)
        assertTrue(started.single().isSupportedFile(gxFile))

        // Background-thread path (cache resolves off the EDT).
        s.invalidateBinaryCache()
        started.clear()
        ApplicationManagerCompat.runOnPooledAndWait { provider.fileOpened(project, gxFile, starter) }
        assertEquals(1, started.size)

        // Cold cache on the EDT: resolution is deferred to a pooled thread, then ensureServerStarted.
        s.invalidateBinaryCache()
        started.clear()
        provider.fileOpened(project, gxFile, starter)
        assertTrue("cold EDT path must not block or use the starter", started.isEmpty())

        val manager = LspServerManager.getInstance(project)
        assertTrue(
            "LspServerManager should start one gx lsp server (state=${serverStates()})",
            waitFor(30_000) { manager.getServersForProvider(GxLspServerSupportProvider::class.java).any { it.state == LspServerState.Running } },
        )
        val server = manager.getServersForProvider(GxLspServerSupportProvider::class.java).single()
        assertTrue(server.descriptor is GxLspServerDescriptor)
        assertEquals("gx-lsp", server.initializeResult?.serverInfo?.name)
        assertEquals(GxLspServerSupportProvider::class.java, server.providerClass)

        // Restart action: invalidates caches and restarts the server for the open .gx editor.
        myFixture.openFileInEditor(gxFile)
        val restart = GxRestartLspAction()
        val e = actionEvent(restart, gxFile)
        restart.update(e)
        assertTrue(e.presentation.isEnabledAndVisible)
        restart.actionPerformed(e)
        assertNull("restart must drop the cached gx lookup", s.cachedGxBinary())
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()

        // Companion restart() helper is a no-op-safe equivalent.
        GxLspServerSupportProvider.restart(project)

        stopGxServers()
        assertTrue(
            "stopServers must shut every gx lsp server down (state=${serverStates()})",
            waitFor(15_000) { manager.getServersForProvider(GxLspServerSupportProvider::class.java).isEmpty() },
        )
        // Back to an unresolvable gx so the open .gx editor does not trigger a new start.
        s.update(GxSettings.State(gxPath = MISSING_BARE))
    }

    // ---------------------------------------------------------------------------------------------
    // 5. Companion & workspace actions

    fun testOpenCompanionGoAction() {
        val tabsGx = myFixture.tempDirFixture.createFile("hud/tabs.gx", "package hud\n\ncomponent Tabs() {\n\t<VBox />\n}\n")
        val tabsGo = myFixture.tempDirFixture.createFile("hud/tabs.go", "package hud\n")
        val tabsGen = myFixture.tempDirFixture.createFile("hud/tabs_gx.go", "package hud\n")
        val lonelyGo = myFixture.tempDirFixture.createFile("hud/lonely.go", "package hud\n")
        val readme = myFixture.tempDirFixture.createFile("hud/README.txt", "x")
        val action = GxOpenCompanionGoAction()

        myFixture.openFileInEditor(tabsGx)
        assertEnabled(action, tabsGx, true)
        perform(action, tabsGx)
        assertSelected(tabsGo)

        assertEnabled(action, tabsGo, true)
        perform(action, tabsGo)
        assertSelected(tabsGx)

        myFixture.openFileInEditor(tabsGen)
        assertEnabled(action, tabsGen, true)
        perform(action, tabsGen)
        assertSelected(tabsGx)

        assertEnabled(action, lonelyGo, false)
        assertEnabled(action, readme, false)

        // Missing companion: confirm -> `<stem>.go` with the .gx package clause, opened in the editor.
        val fresh = myFixture.tempDirFixture.createFile("hud/fresh.gx", "package hud\ncomponent Fresh() {\n\t<VBox />\n}\n")
        myFixture.openFileInEditor(fresh)
        assertNull(fresh.parent.findChild("fresh.go"))
        TestDialogManager.setTestDialog(TestDialog.YES)
        perform(action, fresh)
        TestDialogManager.setTestDialog(TestDialog.DEFAULT)
        val freshGo = fresh.parent.findChild("fresh.go")
        assertNotNull("fresh.go must be created", freshGo)
        assertEquals("package hud\n", VfsUtilCore.loadText(freshGo!!))
        assertEquals("package hud\n", File(freshGo.path).readText())
        assertSelected(freshGo)
        val caret = FileEditorManager.getInstance(project).selectedTextEditor?.caretModel?.offset
        assertEquals("caret goes after the package clause", "package hud\n".length, caret)

        // Unsaved .gx buffer text wins over the disk content for the package clause.
        val draft = myFixture.tempDirFixture.createFile("hud/draft.gx", "package old\n")
        myFixture.openFileInEditor(draft)
        com.intellij.openapi.command.WriteCommandAction.runWriteCommandAction(project) {
            FileDocumentManager.getInstance().getDocument(draft)!!.setText("package fresh_pkg\ncomponent D() {\n\t<VBox />\n}\n")
        }
        TestDialogManager.setTestDialog(TestDialog.YES)
        perform(action, draft)
        TestDialogManager.setTestDialog(TestDialog.DEFAULT)
        assertEquals("package fresh_pkg\n", VfsUtilCore.loadText(draft.parent.findChild("draft.go")!!))

        // Declined -> nothing is created.
        val nope = myFixture.tempDirFixture.createFile("hud/nope.gx", "package hud\n")
        myFixture.openFileInEditor(nope)
        TestDialogManager.setTestDialog(TestDialog.NO)
        perform(action, nope)
        TestDialogManager.setTestDialog(TestDialog.DEFAULT)
        assertNull(nope.parent.findChild("nope.go"))
        assertFalse(File(nope.parent.path, "nope.go").exists())
        assertSelected(nope)
    }

    fun testOpenGeneratedGoAction() {
        val tabsGx = myFixture.tempDirFixture.createFile("gen/tabs.gx", "package hud\n\ncomponent Tabs() {\n\t<VBox />\n}\n")
        val tabsGo = myFixture.tempDirFixture.createFile("gen/tabs.go", "package hud\n")
        val tabsGen = myFixture.tempDirFixture.createFile("gen/tabs_gx.go", "// Code generated by gx. DO NOT EDIT.\npackage hud\n")
        val lonelyGo = myFixture.tempDirFixture.createFile("gen/lonely.go", "package hud\n")
        val action = GxOpenGeneratedGoAction()

        assertEnabled(action, tabsGx, true)
        assertEnabled(action, tabsGo, true)
        assertEnabled(action, tabsGen, false)
        assertEnabled(action, lonelyGo, false)

        myFixture.openFileInEditor(tabsGx)
        perform(action, tabsGx)
        assertTrue("tabs_gx.go must be opened", FileEditorManager.getInstance(project).isFileOpen(tabsGen))

        FileEditorManager.getInstance(project).closeFile(tabsGen)
        myFixture.openFileInEditor(tabsGo)
        perform(action, tabsGo)
        assertTrue(FileEditorManager.getInstance(project).isFileOpen(tabsGen))

        // Missing generated file + "Cancel" -> no gx generate run, nothing opened.
        val other = myFixture.tempDirFixture.createFile("gen/other.gx", "package hud\n")
        TestDialogManager.setTestDialog(TestDialog.NO)
        perform(action, other)
        TestDialogManager.setTestDialog(TestDialog.DEFAULT)
        assertNull(other.parent.findChild("other_gx.go"))
    }

    fun testSaveVfsRefreshListener() {
        val gxFile = myFixture.tempDirFixture.createFile("save/panel.gx", "package hud\n\ncomponent Panel() {\n\t<VBox />\n}\n")
        val dir = gxFile.parent
        dir.children // load the directory listing so new on-disk files stay unknown until a refresh
        val generated = File(dir.path, "panel_gx.go")
        generated.writeText("package hud\n")
        assertNull("precondition: VFS must not know panel_gx.go before the refresh", dir.findChild("panel_gx.go"))
        val document = FileDocumentManager.getInstance().getDocument(gxFile)!!

        // generateOnSave=false -> no refresh is scheduled.
        settings().update(GxSettings.State(gxPath = MISSING_BARE, generateOnSave = false))
        GxSaveVfsRefreshListener(project).beforeDocumentSaving(document)
        waitFor(2_000) { false }
        assertNull("generate-on-save disabled must not refresh panel_gx.go", dir.findChild("panel_gx.go"))

        // generateOnSave=true -> delayed async VFS refresh picks up the regenerated file.
        settings().update(GxSettings.State(gxPath = MISSING_BARE, generateOnSave = true))
        GxSaveVfsRefreshListener(project).beforeDocumentSaving(document)
        assertTrue("panel_gx.go must appear in the VFS after save", waitFor(10_000) { dir.findChild("panel_gx.go") != null })

        // Non-.gx documents are ignored.
        val goFile = myFixture.tempDirFixture.createFile("save/panel.go", "package hud\n")
        GxSaveVfsRefreshListener(project).beforeDocumentSaving(FileDocumentManager.getInstance().getDocument(goFile)!!)

        // Application-level registration (no-arg constructor) resolves the owning project itself.
        GxSaveVfsRefreshListener().beforeDocumentSaving(document)
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
    }

    // ---------------------------------------------------------------------------------------------
    // helpers

    private fun settings(): GxSettings = GxSettings.getInstance(project)

    private fun stopGxServers() {
        LspServerManager.getInstance(project).stopServers(GxLspServerSupportProvider::class.java)
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
    }

    private fun serverStates(): String =
        LspServerManager.getInstance(project).getServersForProvider(GxLspServerSupportProvider::class.java).joinToString { it.state.name }

    private fun actionEvent(action: AnAction, file: VirtualFile): AnActionEvent {
        val ctx = SimpleDataContext.builder()
            .add(CommonDataKeys.PROJECT, project)
            .add(CommonDataKeys.VIRTUAL_FILE, file)
            .build()
        return TestActionEvent.createTestEvent(action, ctx)
    }

    private fun assertEnabled(action: AnAction, file: VirtualFile, expected: Boolean) {
        val e = actionEvent(action, file)
        action.update(e)
        assertEquals("${action.javaClass.simpleName} enabled for ${file.name}", expected, e.presentation.isEnabledAndVisible)
    }

    private fun perform(action: AnAction, file: VirtualFile) {
        val e = actionEvent(action, file)
        action.update(e)
        action.actionPerformed(e)
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
    }

    private fun assertSelected(file: VirtualFile) {
        val selected = FileEditorManager.getInstance(project).selectedFiles.toList()
        assertTrue("expected ${file.name} selected, got ${selected.map { it.name }}", selected.firstOrNull() == file)
    }

    /** waitFor pumps the EDT queue until [cond] holds or [timeoutMs] elapses. */
    private fun waitFor(timeoutMs: Long, cond: () -> Boolean): Boolean {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            if (cond()) return true
            Thread.sleep(20)
        }
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
        return cond()
    }

    private fun tempIoDir(prefix: String): File {
        val dir = FileUtil.createTempDirectory(prefix, null, true).canonicalFile
        VfsRootAccess.allowRootAccess(testRootDisposable, dir.path)
        return dir
    }

    private fun executableScript(f: File): File {
        f.writeText("#!/bin/sh\nexit 0\n")
        assertTrue(f.setExecutable(true))
        return f.canonicalFile
    }

    /** lspFixtureRoot creates a module that replaces github.com/gradii/gx with this repository (mirrors compiler/lsp writeFixture). */
    private fun lspFixtureRoot(prefix: String): File {
        val root = tempIoDir(prefix)
        val repo = repoRoot()
        root.resolve("go.mod").writeText(
            "module example.com/app\n\ngo 1.27\n\nrequire (\n\tgithub.com/gradii/gx v0.0.0\n\tgithub.com/gradii/signals v0.2.2\n)\n\n" +
                "replace github.com/gradii/gx => ${repo.path}\n",
        )
        File(repo, "go.sum").takeIf { it.isFile }?.copyTo(root.resolve("go.sum"))
        return root
    }

    private fun uri(f: File): String = "file://" + f.canonicalPath

    private fun posParams(uri: String, text: String, marker: String, atStart: Boolean, back: Int = 0): Map<String, Any> {
        val i = text.indexOf(marker)
        assertTrue("marker $marker not found", i >= 0)
        val off = (if (atStart) i else i + marker.length) - back
        val before = text.substring(0, off)
        val line = before.count { it == '\n' }
        val ch = off - (before.lastIndexOf('\n') + 1)
        return mapOf("textDocument" to mapOf("uri" to uri), "position" to mapOf("line" to line, "character" to ch))
    }

    private fun lineOf(text: String, marker: String): Int = text.substring(0, text.indexOf(marker)).count { it == '\n' }

    private fun completionLabels(res: JsonElement): Set<String> {
        val items = when {
            res.isJsonArray -> res.asJsonArray
            res.isJsonObject -> res.asJsonObject.getAsJsonArray("items")
            else -> JsonArray()
        }
        return items.map { it.asJsonObject.get("label").asString }.toSet()
    }

    /** SwingAncestor avoids importing SwingUtilities into the assertion-heavy test body. */
    private object SwingAncestor {
        fun isAncestor(a: java.awt.Component, c: java.awt.Component): Boolean = javax.swing.SwingUtilities.isDescendingFrom(c, a)
    }

    private object ApplicationManagerCompat {
        fun runOnPooledAndWait(r: () -> Unit) {
            com.intellij.openapi.application.ApplicationManager.getApplication().executeOnPooledThread(r).get(60, TimeUnit.SECONDS)
        }
    }

    /** LspJsonRpcClient speaks Content-Length framed JSON-RPC 2.0 (LSP 3.17 base protocol) over a process' stdio. */
    private class LspJsonRpcClient(val process: Process) : AutoCloseable {
        private val gson = Gson()
        private val ids = AtomicInteger(1)
        private val pending = ConcurrentHashMap<Int, CompletableFuture<JsonElement>>()
        private val diagnostics = ConcurrentHashMap<String, JsonArray>()
        @Suppress("PLATFORM_CLASS_MAPPED_TO_KOTLIN") // wait()/notifyAll() monitor
        private val lock = Object()
        val serverRequests = CopyOnWriteArrayList<String>()
        val errors = CopyOnWriteArrayList<String>()
        val stderr = StringBuffer()

        init {
            Thread({ readLoop(BufferedInputStream(process.inputStream)) }, "gx-lsp-test-stdout").apply { isDaemon = true }.start()
            Thread({ process.errorStream.bufferedReader().forEachLine { stderr.appendLine(it) } }, "gx-lsp-test-stderr").apply { isDaemon = true }.start()
        }

        fun request(method: String, params: Any?, timeoutSec: Long = 60): JsonElement {
            val id = ids.getAndIncrement()
            val f = CompletableFuture<JsonElement>()
            pending[id] = f
            send(JsonObject().apply {
                addProperty("jsonrpc", "2.0")
                addProperty("id", id)
                addProperty("method", method)
                if (params != null) add("params", gson.toJsonTree(params))
            })
            return try {
                f.get(timeoutSec, TimeUnit.SECONDS)
            } catch (e: Exception) {
                throw AssertionError("$method failed: ${e.cause ?: e}; stderr: $stderr", e)
            }
        }

        fun notify(method: String, params: Any?) = send(JsonObject().apply {
            addProperty("jsonrpc", "2.0")
            addProperty("method", method)
            if (params != null) add("params", gson.toJsonTree(params))
        })

        fun didOpen(uri: String, languageId: String, text: String) = notify(
            "textDocument/didOpen",
            mapOf("textDocument" to mapOf("uri" to uri, "languageId" to languageId, "version" to 1, "text" to text)),
        )

        fun didChange(uri: String, version: Int, text: String) = notify(
            "textDocument/didChange",
            mapOf("textDocument" to mapOf("uri" to uri, "version" to version), "contentChanges" to listOf(mapOf("text" to text))),
        )

        fun awaitDiagnostics(uri: String, timeoutMs: Long, pred: (JsonArray) -> Boolean): JsonArray {
            val deadline = System.currentTimeMillis() + timeoutMs
            synchronized(lock) {
                while (true) {
                    diagnostics[uri]?.let { if (pred(it)) return it }
                    val left = deadline - System.currentTimeMillis()
                    if (left <= 0) throw AssertionError("no matching diagnostics for $uri: ${diagnostics[uri]}; stderr: $stderr")
                    lock.wait(left)
                }
            }
        }

        private fun send(msg: JsonObject) {
            val body = gson.toJson(msg).toByteArray(StandardCharsets.UTF_8)
            synchronized(this) {
                val out = process.outputStream
                out.write("Content-Length: ${body.size}\r\n\r\n".toByteArray(StandardCharsets.US_ASCII))
                out.write(body)
                out.flush()
            }
        }

        private fun readLoop(input: InputStream) {
            try {
                while (true) {
                    var len = -1
                    while (true) {
                        val line = readHeaderLine(input) ?: return
                        if (line.isEmpty()) break
                        if (line.startsWith("Content-Length:", ignoreCase = true)) len = line.substringAfter(':').trim().toInt()
                    }
                    if (len < 0) {
                        errors += "frame without Content-Length"
                        return
                    }
                    val buf = input.readNBytes(len)
                    if (buf.size < len) return
                    dispatch(JsonParser.parseString(String(buf, StandardCharsets.UTF_8)).asJsonObject)
                }
            } catch (t: Throwable) {
                if (process.isAlive) errors += "reader: $t"
            } finally {
                pending.values.forEach { it.completeExceptionally(IllegalStateException("gx lsp stdout closed")) }
            }
        }

        private fun dispatch(msg: JsonObject) {
            val method = msg.get("method")?.asString
            val id = msg.get("id")
            when {
                method != null && id != null -> {
                    // Server -> client request (e.g. window/workDoneProgress/create): acknowledge with null.
                    serverRequests += method
                    send(JsonObject().apply {
                        addProperty("jsonrpc", "2.0")
                        add("id", id)
                        add("result", JsonNull.INSTANCE)
                    })
                }
                id != null -> {
                    val f = pending.remove(id.asInt) ?: return
                    val err = msg.get("error")
                    if (err != null && !err.isJsonNull) f.completeExceptionally(IllegalStateException("rpc error $err"))
                    else f.complete(msg.get("result") ?: JsonNull.INSTANCE)
                }
                method == "textDocument/publishDiagnostics" -> {
                    val p = msg.getAsJsonObject("params")
                    synchronized(lock) {
                        diagnostics[p.get("uri").asString] = p.getAsJsonArray("diagnostics")
                        lock.notifyAll()
                    }
                }
            }
        }

        private fun readHeaderLine(input: InputStream): String? {
            val bytes = ByteArrayOutputStream()
            while (true) {
                val b = input.read()
                if (b < 0) return null
                if (b == '\n'.code) break
                bytes.write(b)
            }
            return bytes.toString(StandardCharsets.US_ASCII).trimEnd('\r')
        }

        override fun close() {
            if (process.isAlive) {
                process.destroy()
                if (!process.waitFor(5, TimeUnit.SECONDS)) process.destroyForcibly()
            }
        }
    }

    companion object {
        /** MISSING_BARE is a bare tool name that resolves nowhere (keeps auto-start off between tests). */
        private val MISSING_BARE = "gx-missing-bin-" + UUID.randomUUID().toString().substring(0, 8)

        private const val CARD_GO = "package ui\n\nfunc (u *Card) greeting() string { return \"hi\" }\n"

        private const val CARD_GX = "package ui\n" +
            "\n" +
            "// Card shows a greeting.\n" +
            "component (u *Card) Card() {\n" +
            "\t<VBox>\n" +
            "\t\t<Label text={u.greeting()} />\n" +
            "\t\t<Badge />\n" +
            "\t</VBox>\n" +
            "}\n" +
            "\n" +
            "// Badge is a small label.\n" +
            "component (u *Badge) Badge() {\n" +
            "\t<Label text=\"b\" />\n" +
            "}\n"

        private const val BAD_GX_UNFORMATTED = "package bad\n" +
            "\n" +
            "component (u *Bad) Bad() {\n" +
            "    <VBox>\n" +
            "        <Button label=\"x\" @Clik={u.go()} />\n" +
            "    </VBox>\n" +
            "}\n"

        private fun repoRoot(): File = File(System.getProperty("gx.repoRoot") ?: "../..").canonicalFile

        /**
         * A freshly built `gx` (CGO_ENABLED=0 go build ./cmd/gx), falling back to an installed one. It lives
         * under the Gradle project's build/ dir: the test framework deletes per-test temp dirs in tearDown.
         */
        private val gxBinary: String? by lazy {
            val repo = repoRoot()
            val go = GxPaths.resolveGoBinary()
            if (go != null && File(repo, "cmd/gx").isDirectory) {
                val out = File(System.getProperty("user.dir"), "build/gx-test-bin").apply { mkdirs() }
                val exe = File(out, "gx")
                exe.delete()
                val pb = ProcessBuilder(go, "build", "-o", exe.path, "./cmd/gx").directory(repo).redirectErrorStream(true)
                pb.environment()["CGO_ENABLED"] = "0"
                val p = pb.start()
                val log = p.inputStream.bufferedReader().readText()
                if (p.waitFor(300, TimeUnit.SECONDS) && p.exitValue() == 0 && exe.canExecute()) {
                    return@lazy exe.canonicalPath
                }
                System.err.println("go build ./cmd/gx failed, falling back to an installed gx:\n$log")
            }
            GxPaths.resolveGxBinary("gx", null)
        }

        private fun realGxBinary(): String {
            val path = gxBinary ?: throw AssertionError("no gx binary: go build ./cmd/gx failed and gx is not installed")
            junit.framework.TestCase.assertTrue("gx binary vanished: $path", File(path).canExecute())
            return path
        }
    }
}
