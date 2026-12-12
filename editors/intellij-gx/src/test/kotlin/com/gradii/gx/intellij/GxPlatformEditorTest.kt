// IU-251 (sinceBuild) ships only the LspServer* LSP API; GO-263 renamed it to LspClient* and keeps the
// old names as deprecated aliases. Using the 251 names is required for 251..263 compatibility.
@file:Suppress("DEPRECATION")

package com.gradii.gx.intellij

import com.gradii.gx.intellij.editor.GxStyleColorLineMarkerProvider
import com.gradii.gx.intellij.lang.GxColorSettingsPage
import com.gradii.gx.intellij.lang.GxFile
import com.gradii.gx.intellij.lang.GxFileType
import com.gradii.gx.intellij.lang.GxLanguage
import com.gradii.gx.intellij.lang.GxSyntaxHighlighter
import com.gradii.gx.intellij.lang.GxTokenTypes
import com.gradii.gx.intellij.lsp.GxLspServerSupportProvider
import com.gradii.gx.intellij.settings.GxSettings
import com.intellij.codeInsight.daemon.LineMarkerInfo
import com.intellij.codeInsight.highlighting.BraceMatchingUtil
import com.intellij.lang.folding.LanguageFolding
import com.intellij.openapi.actionSystem.IdeActions
import com.intellij.openapi.editor.colors.TextAttributesKey
import com.intellij.openapi.editor.impl.DocumentMarkupModel
import com.intellij.openapi.fileTypes.FileTypeManager
import com.intellij.openapi.fileTypes.SyntaxHighlighterFactory
import com.intellij.openapi.options.colors.ColorSettingsPages
import com.intellij.openapi.util.IconLoader
import com.intellij.openapi.util.TextRange
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.psi.tree.IElementType
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.util.ui.ColorIcon
import java.awt.Color
import java.awt.image.BufferedImage

/**
 * Headless IntelliJ Platform integration tests exercising the `.gx` language and editor
 * extension points registered in `META-INF/plugin.xml`:
 *
 *  1. FileType, Language, PSI & SVG Icons
 *  2. SyntaxHighlighter (all 4 zones) & ColorSettingsPage
 *  3. Commenter (line `//` and block `/* ... */`)
 *  4. Brace Matching (`{}`, `()`, `[]` across header, `<style>`, directives, and Go expressions)
 *  5. Code Folding (`/* ... */`, `<style>`, `component`, `<Panel>`, self-closing `<Button/>`, `@for`)
 *  6. Auto-Close `</Tag>` (`GxAutoCloseTypedHandler` positive & negative cases)
 *  7. Gutter Color Swatches (`GxStyleColorLineMarkerProvider` inside vs outside `<style>`)
 */
class GxPlatformEditorTest : BasePlatformTestCase() {

    private lateinit var savedSettings: GxSettings.State

    override fun setUp() {
        super.setUp()
        // Prevent GxLspServerSupportProvider from spawning an external `gx lsp` subprocess during
        // pure editor/PSI tests (GxLspAndActionsTest covers LSP process lifecycle separately).
        val settings = GxSettings.getInstance(project)
        savedSettings = settings.state.copy()
        settings.state.gxPath = "__gx_disabled_for_platform_editor_test__"
        settings.state.autoCloseTags = true
        settings.invalidateBinaryCache()
    }

    override fun tearDown() {
        try {
            LspServerManager.getInstance(project).stopServers(GxLspServerSupportProvider::class.java)
            if (::savedSettings.isInitialized) {
                GxSettings.getInstance(project).loadState(savedSettings)
            }
        } finally {
            super.tearDown()
        }
    }

    // -------------------------------------------------------------------------
    // 1. FileType, Language, PSI & SVG Icons
    // -------------------------------------------------------------------------

    fun testFileTypeLanguagePsiAndSvgIcons() {
        IconLoader.activate()

        val file = myFixture.configureByText(
            "demo.gx",
            """
            package ui

            component Demo() {
            	<VBox />
            }
            """.trimIndent(),
        )

        assertSame(GxFileType.INSTANCE, file.fileType)
        assertSame(GxFileType.INSTANCE, FileTypeManager.getInstance().getFileTypeByFileName("demo.gx"))
        assertSame(GxLanguage, file.language)
        assertTrue("expected GxFile PSI instance, got ${file::class.java.name}", file is GxFile)
        assertEquals("gx", GxFileType.INSTANCE.defaultExtension)
        assertEquals("GX Template", GxFileType.INSTANCE.name)
        assertEquals("GX", GxLanguage.id)
        assertEquals("gx", GxLanguage.displayName)
        assertTrue(GxLanguage.isCaseSensitive)

        val fileTypeIcon = GxFileType.INSTANCE.icon
        assertNotNull(fileTypeIcon)
        assertEquals(16, fileTypeIcon.iconWidth)
        assertEquals(16, fileTypeIcon.iconHeight)

        val expectedIcons = listOf(
            "META-INF/pluginIcon.svg" to (40 to 40),
            "META-INF/pluginIcon_dark.svg" to (40 to 40),
            "icons/gx-file.svg" to (16 to 16),
            "icons/gx-file_dark.svg" to (16 to 16),
        )
        val loader = GxIcons::class.java.classLoader
        for ((resourcePath, size) in expectedIcons) {
            val (expectedW, expectedH) = size
            val url = loader.getResource(resourcePath)
            assertNotNull("missing SVG resource on classpath: $resourcePath", url)
            val svgText = url!!.readText()
            assertTrue("$resourcePath should contain <svg>", svgText.contains("<svg"))

            val icon = IconLoader.getIcon("/$resourcePath", GxIcons::class.java)
            assertNotNull("IconLoader returned null for /$resourcePath", icon)
            assertEquals("$resourcePath width", expectedW, icon.iconWidth)
            assertEquals("$resourcePath height", expectedH, icon.iconHeight)

            // Render the SVG icon onto an ARGB buffer to ensure headless rasterization succeeds.
            val img = BufferedImage(expectedW, expectedH, BufferedImage.TYPE_INT_ARGB)
            val g2 = img.createGraphics()
            try {
                icon.paintIcon(null, g2, 0, 0)
            } finally {
                g2.dispose()
            }
            var nonTransparentPixels = 0
            for (y in 0 until expectedH) {
                for (x in 0 until expectedW) {
                    if ((img.getRGB(x, y) ushr 24) != 0) nonTransparentPixels++
                }
            }
            assertTrue("$resourcePath rendered all-transparent image", nonTransparentPixels > 0)
        }
    }

    // -------------------------------------------------------------------------
    // 2. SyntaxHighlighter & ColorSettingsPage
    // -------------------------------------------------------------------------

    fun testSyntaxHighlighterAcrossFourZones() {
        val src = """
            package ui

            import tk "github.com/gradii/gx/tkit"

            //gx:ignore GX1002
            component (u *Demo) Demo(
            	in Title: string,
            	model Active: int,
            	out Saved(ok bool),
            	slot Slot,
            ) state {
            	<style>
            		.class {
            			padding: 12;
            			bg: ${'$'}surface.card;
            			color: #FF8800;
            			&:hover { border: 1 #112233; }
            		}
            	</style>
            	<VBox gap=8>
            		<tk.TTabs model:Active={u.Active}>
            			<:Slot let:ctx>
            				@if u.ready() {
            					@for (item of u.items(); track item.ID) {
            						<Button label={u.count.Get()} @Click={u.onClick(${'$'}event)} />
            					}
            				}
            			</:Slot>
            		</tk.TTabs>
            	</VBox>
            }
        """.trimIndent()

        val file = myFixture.configureByText("zones.gx", src)
        val highlighter = SyntaxHighlighterFactory.getSyntaxHighlighter(GxLanguage, project, file.virtualFile)
        assertNotNull(highlighter)
        assertTrue("expected GxSyntaxHighlighter, got ${highlighter::class.java.name}", highlighter is GxSyntaxHighlighter)

        data class HighlightedToken(
            val text: String,
            val type: IElementType,
            val start: Int,
            val keys: List<TextAttributesKey>,
        )

        val lexer = highlighter.highlightingLexer
        lexer.start(src)
        val tokens = ArrayList<HighlightedToken>()
        while (lexer.tokenType != null) {
            val tt = lexer.tokenType!!
            val text = src.substring(lexer.tokenStart, lexer.tokenEnd)
            tokens.add(HighlightedToken(text, tt, lexer.tokenStart, highlighter.getTokenHighlights(tt).toList()))
            lexer.advance()
        }

        val badTokens = tokens.filter { it.type == GxTokenTypes.BAD_CHARACTER }
        assertTrue("unexpected BAD_CHARACTER tokens: $badTokens", badTokens.isEmpty())

        fun assertHighlighted(tokenText: String, expectedType: IElementType, expectedKey: TextAttributesKey) {
            val match = tokens.firstOrNull { it.text == tokenText && it.type == expectedType }
            assertNotNull(
                "expected token '$tokenText' of type $expectedType; found ${tokens.filter { it.text == tokenText }}",
                match,
            )
            assertTrue("expected non-empty TextAttributesKey for '$tokenText' ($expectedType)", match!!.keys.isNotEmpty())
            assertTrue(
                "expected '$tokenText' ($expectedType) to highlight with $expectedKey, got ${match.keys}",
                expectedKey in match.keys,
            )
        }

        // Zone 1: Go header & directives
        assertHighlighted("component", GxTokenTypes.COMPONENT_KEYWORD, GxSyntaxHighlighter.COMPONENT_KEYWORD)
        assertHighlighted("Demo", GxTokenTypes.COMPONENT_NAME, GxSyntaxHighlighter.COMPONENT_NAME)
        assertHighlighted("in", GxTokenTypes.PARAM_MODIFIER, GxSyntaxHighlighter.PARAM_MODIFIER)
        assertHighlighted("model", GxTokenTypes.PARAM_MODIFIER, GxSyntaxHighlighter.PARAM_MODIFIER)
        assertHighlighted("out", GxTokenTypes.PARAM_MODIFIER, GxSyntaxHighlighter.PARAM_MODIFIER)
        assertHighlighted("slot", GxTokenTypes.PARAM_MODIFIER, GxSyntaxHighlighter.PARAM_MODIFIER)
        assertHighlighted("state", GxTokenTypes.STATE_KEYWORD, GxSyntaxHighlighter.STATE_KEYWORD)
        assertHighlighted("gx:ignore", GxTokenTypes.IGNORE_DIRECTIVE, GxSyntaxHighlighter.IGNORE_DIRECTIVE)
        assertHighlighted("GX1002", GxTokenTypes.RULE_CODE, GxSyntaxHighlighter.RULE_CODE)

        // Zone 2: <style> DSL
        assertHighlighted("style", GxTokenTypes.STYLE_TAG_NAME, GxSyntaxHighlighter.STYLE_TAG)
        assertHighlighted(".class", GxTokenTypes.STYLE_SELECTOR, GxSyntaxHighlighter.STYLE_SELECTOR)
        assertHighlighted("&", GxTokenTypes.STYLE_NESTING, GxSyntaxHighlighter.STYLE_NESTING)
        assertHighlighted("hover", GxTokenTypes.STYLE_PSEUDO, GxSyntaxHighlighter.STYLE_PSEUDO)
        assertHighlighted("padding", GxTokenTypes.STYLE_PROPERTY, GxSyntaxHighlighter.STYLE_PROPERTY)
        assertHighlighted("\$surface.card", GxTokenTypes.DESIGN_TOKEN, GxSyntaxHighlighter.DESIGN_TOKEN)
        assertHighlighted("#FF8800", GxTokenTypes.HEX_COLOR, GxSyntaxHighlighter.HEX_COLOR)

        // Zone 3: template markup
        assertHighlighted("VBox", GxTokenTypes.WIDGET_TAG, GxSyntaxHighlighter.WIDGET_TAG)
        assertHighlighted("tk", GxTokenTypes.TAG_NAMESPACE, GxSyntaxHighlighter.TAG_NAMESPACE)
        assertHighlighted("TTabs", GxTokenTypes.COMPONENT_TAG, GxSyntaxHighlighter.COMPONENT_TAG)
        assertHighlighted("Slot", GxTokenTypes.SLOT_TAG_NAME, GxSyntaxHighlighter.SLOT_TAG_NAME)
        assertHighlighted("let", GxTokenTypes.ATTR_PREFIX, GxSyntaxHighlighter.ATTR_PREFIX)
        assertHighlighted("ctx", GxTokenTypes.LOCAL_VAR, GxSyntaxHighlighter.LOCAL_VAR)
        assertHighlighted("@if", GxTokenTypes.DIRECTIVE, GxSyntaxHighlighter.DIRECTIVE)
        assertHighlighted("@for", GxTokenTypes.DIRECTIVE, GxSyntaxHighlighter.DIRECTIVE)
        assertHighlighted("\$event", GxTokenTypes.IMPLICIT_VAR, GxSyntaxHighlighter.IMPLICIT_VAR)

        // Zone 4: embedded Go expression `{u.count.Get()}`
        val exprStart = src.indexOf("{u.count.Get()}")
        assertTrue(exprStart >= 0)
        val exprEnd = exprStart + "{u.count.Get()}".length
        val exprTokens = tokens.filter { it.start in exprStart until exprEnd }
        assertTrue(exprTokens.any { it.text == "{" && GxSyntaxHighlighter.EXPR_BRACES in it.keys })
        assertTrue(exprTokens.any { it.text == "u" && GxSyntaxHighlighter.IDENTIFIER in it.keys })
        assertTrue(exprTokens.any { it.text == "count" && GxSyntaxHighlighter.IDENTIFIER in it.keys })
        assertTrue(exprTokens.any { it.text == "Get" && GxSyntaxHighlighter.FUNCTION_CALL in it.keys })
        assertTrue(exprTokens.any { it.text == "(" && GxSyntaxHighlighter.PARENTHESES in it.keys })
        assertTrue(exprTokens.any { it.text == "}" && GxSyntaxHighlighter.EXPR_BRACES in it.keys })

        // Representative zone keys must be distinct TextAttributesKey definitions.
        val distinctZoneKeys = setOf(
            GxSyntaxHighlighter.COMPONENT_KEYWORD,
            GxSyntaxHighlighter.PARAM_MODIFIER,
            GxSyntaxHighlighter.STATE_KEYWORD,
            GxSyntaxHighlighter.IGNORE_DIRECTIVE,
            GxSyntaxHighlighter.STYLE_SELECTOR,
            GxSyntaxHighlighter.STYLE_NESTING,
            GxSyntaxHighlighter.STYLE_PSEUDO,
            GxSyntaxHighlighter.STYLE_PROPERTY,
            GxSyntaxHighlighter.DESIGN_TOKEN,
            GxSyntaxHighlighter.HEX_COLOR,
            GxSyntaxHighlighter.WIDGET_TAG,
            GxSyntaxHighlighter.TAG_NAMESPACE,
            GxSyntaxHighlighter.COMPONENT_TAG,
            GxSyntaxHighlighter.SLOT_TAG_NAME,
            GxSyntaxHighlighter.DIRECTIVE,
            GxSyntaxHighlighter.IMPLICIT_VAR,
            GxSyntaxHighlighter.EXPR_BRACES,
            GxSyntaxHighlighter.FUNCTION_CALL,
            GxSyntaxHighlighter.IDENTIFIER,
        )
        assertEquals(19, distinctZoneKeys.size)
    }

    fun testColorSettingsPage() {
        val page = GxColorSettingsPage()
        assertEquals("gx", page.displayName)
        assertNotNull(page.icon)
        assertNotNull(page.highlighter)
        assertTrue(page.highlighter is GxSyntaxHighlighter)
        assertTrue("attributeDescriptors must not be empty", page.attributeDescriptors.isNotEmpty())
        for (descriptor in page.attributeDescriptors) {
            assertTrue("blank descriptor displayName", descriptor.displayName.isNotBlank())
            assertNotNull("null descriptor key for ${descriptor.displayName}", descriptor.key)
        }

        // Verify plugin.xml registers GxColorSettingsPage in ColorSettingsPages.
        val registered = ColorSettingsPages.getInstance().registeredPages.any { it is GxColorSettingsPage }
        assertTrue("GxColorSettingsPage must be registered in ColorSettingsPages", registered)

        // Verify demoText lexes cleanly with 0 BAD_CHARACTER tokens and full buffer coverage.
        val demo = page.demoText
        assertTrue(demo.isNotBlank())
        val lexer = page.highlighter.highlightingLexer
        lexer.start(demo)
        var expectedOffset = 0
        val badOffsets = ArrayList<Int>()
        while (lexer.tokenType != null) {
            assertEquals("contiguous token offset", expectedOffset, lexer.tokenStart)
            if (lexer.tokenType == GxTokenTypes.BAD_CHARACTER) {
                badOffsets.add(lexer.tokenStart)
            }
            expectedOffset = lexer.tokenEnd
            lexer.advance()
        }
        assertEquals(demo.length, expectedOffset)
        assertTrue("demoText produced BAD_CHARACTER tokens at offsets $badOffsets", badOffsets.isEmpty())
    }

    // -------------------------------------------------------------------------
    // 3. Commenter (`Cmd+/` & `Cmd+Opt+/`)
    // -------------------------------------------------------------------------

    fun testLineAndBlockCommenter() {
        // Line comment (`//`) toggle on a template markup line.
        myFixture.configureByText(
            "line_comment.gx",
            """
            package ui

            component A() {
            	<VBox gap=8><caret>
            		<Label text="hi" />
            	</VBox>
            }
            """.trimIndent(),
        )
        val originalLineDoc = myFixture.editor.document.text

        myFixture.performEditorAction(IdeActions.ACTION_COMMENT_LINE)
        val commentedDoc = myFixture.editor.document.text
        val commentedVBoxLine = commentedDoc.lineSequence().first { it.contains("<VBox gap=8>") }
        assertTrue("expected // line comment on VBox line, got: $commentedVBoxLine", commentedVBoxLine.trimStart().startsWith("//"))

        // ACTION_COMMENT_LINE advances the caret to the next line; move back to uncomment the same line.
        myFixture.editor.caretModel.moveToOffset(commentedDoc.indexOf("<VBox gap=8>"))
        myFixture.performEditorAction(IdeActions.ACTION_COMMENT_LINE)
        assertEquals(originalLineDoc, myFixture.editor.document.text)

        // Block comment (`/* ... */`) wrap and unwrap on a selected span.
        myFixture.configureByText(
            "block_comment.gx",
            """
            package ui

            component A() {
            	<VBox>
            		<selection><Label text="wrapped" /></selection>
            	</VBox>
            }
            """.trimIndent(),
        )
        val originalBlockDoc = myFixture.editor.document.text

        myFixture.performEditorAction(IdeActions.ACTION_COMMENT_BLOCK)
        val blockCommentedDoc = myFixture.editor.document.text
        assertTrue(
            "expected /* ... */ around selected span, got:\n$blockCommentedDoc",
            blockCommentedDoc.contains("/*<Label text=\"wrapped\" />*/"),
        )

        // Place caret inside the block comment with no selection and invoke ACTION_COMMENT_BLOCK to unwrap.
        myFixture.editor.selectionModel.removeSelection()
        myFixture.editor.caretModel.moveToOffset(blockCommentedDoc.indexOf("<Label"))
        myFixture.performEditorAction(IdeActions.ACTION_COMMENT_BLOCK)
        assertEquals(originalBlockDoc, myFixture.editor.document.text)
    }

    // -------------------------------------------------------------------------
    // 4. Brace Matching (`GxBraceMatcher`)
    // -------------------------------------------------------------------------

    fun testBraceMatcher() {
        val src = """
            package ui

            component (u *Demo) Demo(in Items: []string) {
            	<style>
            		.a { padding: 8; }
            	</style>
            	@if u.ok {
            		<PortalTemplate[Item] let:it>
            			<Label text={u.expr(it, u.items[0])} />
            		</PortalTemplate>
            	}
            }
        """.trimIndent()

        val file = myFixture.configureByText("braces.gx", src)

        fun offsetAt(snippet: String, charInSnippet: Char): Int {
            val idx = src.indexOf(snippet)
            assertTrue("missing snippet '$snippet'", idx >= 0)
            val rel = snippet.indexOf(charInSnippet)
            assertTrue("missing '$charInSnippet' in '$snippet'", rel >= 0)
            return idx + rel
        }

        fun assertMatches(label: String, openOffset: Int, expectedCloseOffset: Int) {
            myFixture.editor.caretModel.moveToOffset(openOffset)
            val actualClose = BraceMatchingUtil.getMatchedBraceOffset(myFixture.editor, true, file)
            assertEquals("forward brace match ($label)", expectedCloseOffset, actualClose)

            myFixture.editor.caretModel.moveToOffset(expectedCloseOffset)
            val actualOpen = BraceMatchingUtil.getMatchedBraceOffset(myFixture.editor, false, file)
            assertEquals("reverse brace match ($label)", openOffset, actualOpen)
        }

        // 1. Component block `{ ... }`
        assertMatches(
            "component body {}",
            offsetAt("[]string) {", '{'),
            src.lastIndexOf('}'),
        )
        // 2. `<style> .a { ... } </style>`
        assertMatches(
            "<style> rule {}",
            offsetAt(".a {", '{'),
            offsetAt("8; }", '}'),
        )
        // 3. `@if cond { ... }`
        assertMatches(
            "@if block {}",
            offsetAt("@if u.ok {", '{'),
            offsetAt("</PortalTemplate>\n\t}", '}'),
        )
        // 4. Embedded Go expression `{u.expr(...)}`
        assertMatches(
            "embedded Go expression {}",
            offsetAt("{u.expr", '{'),
            offsetAt("[0])}", '}'),
        )
        // 5. Parentheses `(...)` in component signature and Go call
        assertMatches(
            "component parameter list ()",
            offsetAt("Demo(in", '('),
            offsetAt("[]string)", ')'),
        )
        assertMatches(
            "Go call ()",
            offsetAt("expr(it", '('),
            offsetAt("[0])}", ')'),
        )
        // 6. Brackets `[...]` in slice type, generic structural tag, and Go index
        assertMatches(
            "header slice []",
            offsetAt("[]string", '['),
            offsetAt("[]string", ']'),
        )
        assertMatches(
            "generic tag [Item]",
            offsetAt("[Item]", '['),
            offsetAt("[Item]", ']'),
        )
        assertMatches(
            "Go index [0]",
            offsetAt("[0]", '['),
            offsetAt("[0]", ']'),
        )
    }

    // -------------------------------------------------------------------------
    // 5. Code Folding (`GxFoldingBuilder`)
    // -------------------------------------------------------------------------

    fun testCodeFolding() {
        val src = """
            package ui

            /*
             * Card doc comment
             * spans multiple lines.
             */
            component (u *Card) Card() {
            	<style>
            		.card { padding: 8; }
            	</style>
            	<Panel class="card">
            		<Button
            			label="Save"
            			@Click={u.save()}
            		/>
            		@for (item of u.items(); track item.ID) {
            			<Label text={item.Name} />
            		}
            		<Label text="single-line" />
            	</Panel>
            }
        """.trimIndent()

        val file = myFixture.configureByText("folding.gx", src)
        val foldingBuilder = LanguageFolding.INSTANCE.forLanguage(GxLanguage)
        assertNotNull("LanguageFolding must return GxFoldingBuilder for GxLanguage", foldingBuilder)

        val descriptors = foldingBuilder.buildFoldRegions(file.node, myFixture.editor.document)
        val actualFolds = descriptors.associate { it.range to it.placeholderText }

        fun assertFold(expectedStart: Int, expectedEnd: Int, expectedPlaceholder: String) {
            val range = TextRange(expectedStart, expectedEnd)
            val placeholder = actualFolds[range]
            assertNotNull(
                "missing fold at $range ('$expectedPlaceholder'); actual folds: $actualFolds",
                placeholder,
            )
            assertEquals("placeholder for $range", expectedPlaceholder, placeholder)
        }

        // 1. Multi-line block comment `/* ... */`
        val commentStart = src.indexOf("/*")
        val commentEnd = src.indexOf("*/") + 2
        assertFold(commentStart, commentEnd, "/*...*/")

        // 2. Multi-line `component` body `{ ... }`
        val compBraceStart = src.indexOf('{', src.indexOf("Card()"))
        val compBraceEnd = src.lastIndexOf('}') + 1
        assertFold(compBraceStart, compBraceEnd, "{...}")

        // 3. Multi-line `<style>...</style>`
        val styleStart = src.indexOf("<style>")
        val styleEnd = src.indexOf("</style>") + "</style>".length
        assertFold(styleStart, styleEnd, "<style>...</style>")

        // 4. Multi-line `<Panel>...</Panel>`
        val panelStart = src.indexOf("<Panel")
        val panelEnd = src.indexOf("</Panel>") + "</Panel>".length
        assertFold(panelStart, panelEnd, "<Panel>...</Panel>")

        // 5. Multi-line self-closing `<Button\n...\n/>`
        val buttonStart = src.indexOf("<Button")
        val buttonEnd = src.indexOf("/>", buttonStart) + 2
        assertFold(buttonStart, buttonEnd, "<Button .../>")

        // 6. Multi-line `@for (...) { ... }`
        val forBraceStart = src.indexOf('{', src.indexOf("@for"))
        val forCloseMarker = "\t\t}\n\t\t<Label text=\"single-line\""
        val forBraceEnd = src.indexOf(forCloseMarker) + "\t\t}".length
        assertFold(forBraceStart, forBraceEnd, "{...}")

        // Single-line tags must NOT fold.
        val singleLineLabelStart = src.indexOf("<Label text=\"single-line\"")
        assertTrue(
            "single-line <Label /> should not produce a fold descriptor",
            descriptors.none { it.range.startOffset == singleLineLabelStart },
        )
    }

    // -------------------------------------------------------------------------
    // 6. Auto-Close `</Tag>` (`GxAutoCloseTypedHandler`)
    // -------------------------------------------------------------------------

    fun testAutoCloseTagsPositiveCases() {
        // 1. Native widget `<VBox gap=8>` -> `<VBox gap=8><caret></VBox>`
        myFixture.configureByText(
            "a.gx",
            "package ui\ncomponent A() {\n\t<VBox gap=8<caret>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<VBox gap=8><caret></VBox>\n}",
        )

        // 2. Namespaced component `<tk.TTabs model:Active={u.tab}>` -> `</tk.TTabs>`
        myFixture.configureByText(
            "b.gx",
            "package ui\ncomponent A() {\n\t<tk.TTabs model:Active={u.tab}<caret>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<tk.TTabs model:Active={u.tab}><caret></tk.TTabs>\n}",
        )

        // 3. Named slot `<:Header let:ctx>` -> `</:Header>`
        myFixture.configureByText(
            "c.gx",
            "package ui\ncomponent A() {\n\t<tk.TTabs>\n\t\t<:Header let:ctx<caret>\n\t</tk.TTabs>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<tk.TTabs>\n\t\t<:Header let:ctx><caret></:Header>\n\t</tk.TTabs>\n}",
        )

        // 4. Generic structural tag `<PortalTemplate[Item] let:it>` -> `</PortalTemplate>`
        myFixture.configureByText(
            "d.gx",
            "package ui\ncomponent A() {\n\t<PortalTemplate[Item] let:it<caret>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<PortalTemplate[Item] let:it><caret></PortalTemplate>\n}",
        )
    }

    fun testAutoCloseTagsNegativeCases() {
        // 1. Self-closing `<Label text="x" />`
        myFixture.configureByText(
            "neg_self_close.gx",
            "package ui\ncomponent A() {\n\t<Label text=\"x\" /<caret>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<Label text=\"x\" /><caret>\n}",
        )

        // 2. `<style>`
        myFixture.configureByText(
            "neg_style.gx",
            "package ui\ncomponent A() {\n\t<style<caret>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<style><caret>\n}",
        )

        // 3. Already-closed `<VBox></VBox>`
        myFixture.configureByText(
            "neg_already_closed.gx",
            "package ui\ncomponent A() {\n\t<VBox<caret></VBox>\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<VBox><caret></VBox>\n}",
        )

        // 4. Comparison `>` inside a Go `{ ... }` expression
        myFixture.configureByText(
            "neg_comparison.gx",
            "package ui\ncomponent A() {\n\t<Label hidden={a <caret> b} />\n}",
        )
        myFixture.type('>')
        myFixture.checkResult(
            "package ui\ncomponent A() {\n\t<Label hidden={a ><caret> b} />\n}",
        )

        // 5. Setting `autoCloseTags = false` disables auto-closing (restored to `true` in finally).
        val settings = GxSettings.getInstance(project)
        settings.state.autoCloseTags = false
        try {
            myFixture.configureByText(
                "neg_disabled.gx",
                "package ui\ncomponent A() {\n\t<VBox gap=8<caret>\n}",
            )
            myFixture.type('>')
            myFixture.checkResult(
                "package ui\ncomponent A() {\n\t<VBox gap=8><caret>\n}",
            )
        } finally {
            settings.state.autoCloseTags = true
        }
    }

    // -------------------------------------------------------------------------
    // 7. Gutter Color Swatches (`GxStyleColorLineMarkerProvider`)
    // -------------------------------------------------------------------------

    fun testGutterColorSwatches() {
        val src = """
            package ui

            component Card() {
            	<style>
            		.card { bg: ${'$'}surface.card; border: 1 #FF8800; shadow: 0 2 8 #11223380; }
            	</style>
            	// #FF8800 in comment outside <style>
            	<Label text="#FF8800" />
            	<VBox>#FF8800</VBox>
            }
        """.trimIndent()

        myFixture.configureByText("colors.gx", src)
        myFixture.doHighlighting()

        // Query LineMarkerInfo entries from DocumentMarkupModel (works across both IU-251 and GO-263,
        // whereas DaemonCodeAnalyzerImpl.getLineMarkers was removed in 2026.3).
        val markers = DocumentMarkupModel.forDocument(myFixture.editor.document, project, true)
            .allHighlighters
            .mapNotNull { (it.gutterIconRenderer as? LineMarkerInfo.LineMarkerGutterIconRenderer<*>)?.lineMarkerInfo }
            .sortedBy { it.startOffset }

        val styleCloseOffset = src.indexOf("</style>")
        assertEquals(
            "expected exactly 3 style color markers (none for #FF8800 outside <style>), got: ${markers.map { it.element?.text to it.startOffset }}",
            3,
            markers.size,
        )
        assertTrue(
            "all color markers must originate inside <style>",
            markers.all { it.startOffset < styleCloseOffset },
        )

        fun assertColorMarker(marker: LineMarkerInfo<*>, expectedText: String, expectedColor: Color, clickable: Boolean) {
            assertEquals(expectedText, marker.element?.text)
            val icon = marker.icon
            assertNotNull("missing gutter icon for $expectedText", icon)
            assertEquals("$expectedText icon width", 12, icon!!.iconWidth)
            assertEquals("$expectedText icon height", 12, icon.iconHeight)
            assertTrue("expected ColorIcon for $expectedText, got ${icon::class.java.name}", icon is ColorIcon)
            assertEquals("$expectedText swatch color", expectedColor, (icon as ColorIcon).iconColor)
            if (clickable) {
                assertNotNull("hex color $expectedText should have a color-chooser navigationHandler", marker.navigationHandler)
            } else {
                assertNull("design token $expectedText should be preview-only (no navigationHandler)", marker.navigationHandler)
            }
        }

        // 1. `$surface.card` design token (`0x181B24` in gx-dark)
        assertColorMarker(
            markers[0],
            "\$surface.card",
            GxStyleColorLineMarkerProvider.DARK_TOKENS.getValue("\$surface.card"),
            clickable = false,
        )
        // 2. `#FF8800` opaque hex color
        assertColorMarker(
            markers[1],
            "#FF8800",
            Color(0xFF, 0x88, 0x00),
            clickable = true,
        )
        // 3. `#11223380` translucent RGBA hex color
        assertColorMarker(
            markers[2],
            "#11223380",
            Color(0x11, 0x22, 0x33, 0x80),
            clickable = true,
        )
    }
}
