package com.gradii.gx.intellij

import com.gradii.gx.intellij.util.CompanionKind
import com.gradii.gx.intellij.util.GxPaths
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.io.File
import java.nio.file.Files

/** Mirrors the `src/paths.ts` unit tests in editors/vscode-gx/test/validate_grammar.mjs. */
class GxPathsTest {
    @Test
    fun companionPathsFromGx() {
        val p = GxPaths.companionPaths("/w/tkit/tabs.gx")
        assertEquals(CompanionKind.GX, p.kind)
        assertEquals("/w/tkit/tabs.gx", p.gx)
        assertEquals("/w/tkit/tabs.go", p.go)
        assertEquals("/w/tkit/tabs_gx.go", p.generated)
    }

    @Test
    fun companionPathsFromGenerated() {
        val p = GxPaths.companionPaths("/w/tkit/tabs_gx.go")
        assertEquals(CompanionKind.GENERATED, p.kind)
        assertEquals("/w/tkit/tabs.gx", p.gx)
        assertEquals("/w/tkit/tabs.go", p.go)
        assertEquals("/w/tkit/tabs_gx.go", p.generated)
    }

    @Test
    fun companionPathsFromGo() {
        val p = GxPaths.companionPaths("/w/tkit/tabs.go")
        assertEquals(CompanionKind.GO, p.kind)
        assertEquals("/w/tkit/tabs.gx", p.gx)
        assertEquals("/w/tkit/tabs_gx.go", p.generated)
    }

    @Test
    fun companionPathsOtherAndBareNames() {
        val other = GxPaths.companionPaths("/w/tkit/tabs.txt")
        assertEquals(CompanionKind.OTHER, other.kind)
        assertEquals("/w/tkit/tabs.gx", other.gx)

        val bare = GxPaths.companionPaths("meter_card.gx")
        assertEquals(CompanionKind.GX, bare.kind)
        assertEquals("meter_card.go", bare.go)
        assertEquals("meter_card_gx.go", bare.generated)

        // A leading dot is not an extension (path.extname semantics).
        assertEquals("/w/.hidden.gx", GxPaths.companionPaths("/w/.hidden").gx)
    }

    @Test
    fun packageNameOf() {
        assertEquals("hud", GxPaths.packageNameOf("// x\npackage hud\n"))
        assertEquals("tkit", GxPaths.packageNameOf("  package tkit // comment\n\nimport \"fmt\""))
        assertNull(GxPaths.packageNameOf("// no package clause\n<VBox/>"))
    }

    @Test
    fun autoCloseOpenTags() {
        assertEquals("VBox", GxPaths.tagToAutoClose("\t<VBox gap=8>"))
        assertEquals("tk.TTabs", GxPaths.tagToAutoClose("<tk.TTabs model:Selected={u.tab}>"))
        assertEquals(":Bar", GxPaths.tagToAutoClose("<:Bar let:ctx>"))
        assertEquals("PortalTemplate", GxPaths.tagToAutoClose("<PortalTemplate[User] let:user>"))
        assertEquals("Label", GxPaths.tagToAutoClose("<Label hidden={a > b}>"))
        assertEquals("Button", GxPaths.tagToAutoClose("<Button\n\tlabel=\"x\"\n>"))
        assertEquals("Panel", GxPaths.tagToAutoClose("<VBox>\n\t<Panel class=\"card\">"))
        assertEquals("Label", GxPaths.tagToAutoClose("<Label text={fmt.Sprintf(\"%d>\", '}')}>"))
    }

    @Test
    fun noAutoClose() {
        assertNull("self-closing", GxPaths.tagToAutoClose("<Label text=\"x\" />"))
        assertNull("closing tag", GxPaths.tagToAutoClose("</VBox>"))
        assertNull("<style> is handled by brace pairing", GxPaths.tagToAutoClose("<style>"))
        assertNull("unbalanced {", GxPaths.tagToAutoClose("<Label text={a >"))
        assertNull("comparison operators", GxPaths.tagToAutoClose("@if a < b && c >"))
        assertNull("no trailing >", GxPaths.tagToAutoClose("<VBox gap=8"))
        assertNull("unterminated string", GxPaths.tagToAutoClose("<Label text=\"a>"))
        assertNull("empty", GxPaths.tagToAutoClose(""))
    }

    @Test
    fun resolveExplicitExecutable() {
        val dir = Files.createTempDirectory("gx-paths-test").toFile()
        try {
            val gx = File(dir, "gx-custom").apply {
                writeText("#!/bin/sh\n")
                setExecutable(true)
            }
            if (!gx.canExecute()) return // e.g. filesystems without an executable bit
            assertEquals(gx.absolutePath, GxPaths.resolveGxBinary(gx.absolutePath, null))
            assertEquals(gx.absolutePath, GxPaths.resolveGoplsBinary(gx.absolutePath))

            // Project-local bin/gx is the last fallback.
            val bin = File(dir, "bin").apply { mkdirs() }
            val local = File(bin, "gx-project-only-tool").apply {
                writeText("#!/bin/sh\n")
                setExecutable(true)
            }
            assertEquals(local.absolutePath, GxPaths.resolveGxBinary("gx-project-only-tool", dir.absolutePath))
        } finally {
            dir.deleteRecursively()
        }
    }
}
