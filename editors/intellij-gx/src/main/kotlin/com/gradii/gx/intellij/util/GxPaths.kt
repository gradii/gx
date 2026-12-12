// Pure path helpers and gx/go/gopls tool resolution for the gx IntelliJ plugin.
//
// Ported from editors/vscode-gx/src/paths.ts (companionPaths, packageNameOf, tagToAutoClose,
// attrsBalanced). The tool resolution order mirrors the VS Code extension's README, plus a
// `~/go/bin` fallback. Everything except the resolve* functions is side-effect free and does
// not touch IntelliJ services, so it is unit-tested without starting an IDE.

package com.gradii.gx.intellij.util

import java.io.File
import java.util.concurrent.TimeUnit

/** Which member of the `.gx` / `.go` / `_gx.go` companion set a path names. */
enum class CompanionKind { GX, GO, GENERATED, OTHER }

/**
 * Companion file set for a `.gx` component file. If the input path is absolute, every path here
 * is absolute too (same directory as the input, same separators).
 */
data class CompanionPaths(
    /** `<dir>/<stem>.gx` */
    val gx: String,
    /** `<dir>/<stem>.go` (hand-written companion state & methods) */
    val go: String,
    /** `<dir>/<stem>_gx.go` (AOT output of `gx generate`) */
    val generated: String,
    /** Kind of the input path. */
    val kind: CompanionKind,
)

object GxPaths {
    private val PACKAGE_RE = Regex("""^\s*package\s+([A-Za-z_][A-Za-z0-9_]*)""", RegexOption.MULTILINE)

    // paths.ts: /^<(:?[A-Za-z_][\w.]*)(\[[^\]]*\])?(?=[\s>])([\s\S]*)>$/ (used with matchEntire).
    private val OPEN_TAG_RE = Regex("""<(:?[A-Za-z_][\w.]*)(\[[^\]]*\])?(?=[\s>])([\s\S]*)>""")

    private val IS_WINDOWS = System.getProperty("os.name").orEmpty().startsWith("Windows", ignoreCase = true)

    // ---------------------------------------------------------------------------------------------
    // Pure helpers (paths.ts)

    /** Computes the `.gx` / `.go` / `_gx.go` triple for any member of the set. */
    @JvmStatic
    fun companionPaths(path: String): CompanionPaths {
        val sep = lastSeparatorIndex(path)
        val dir = path.substring(0, sep + 1) // keeps the trailing separator ("" for bare names)
        val base = path.substring(sep + 1)
        val stem: String
        val kind: CompanionKind
        when {
            base.endsWith("_gx.go") -> {
                stem = base.removeSuffix("_gx.go")
                kind = CompanionKind.GENERATED
            }
            base.endsWith(".gx") -> {
                stem = base.removeSuffix(".gx")
                kind = CompanionKind.GX
            }
            base.endsWith(".go") -> {
                stem = base.removeSuffix(".go")
                kind = CompanionKind.GO
            }
            else -> {
                // path.extname: the last '.' that is not the first character of the basename.
                val dot = base.lastIndexOf('.')
                stem = if (dot > 0) base.substring(0, dot) else base
                kind = CompanionKind.OTHER
            }
        }
        return CompanionPaths(
            gx = "$dir$stem.gx",
            go = "$dir$stem.go",
            generated = "$dir${stem}_gx.go",
            kind = kind,
        )
    }

    /** Extracts the `package <name>` clause from `.gx` (or Go) source. */
    @JvmStatic
    fun packageNameOf(src: String): String? = PACKAGE_RE.find(src)?.groupValues?.get(1)

    /**
     * Finds the tag name to auto-close, given the text that ends right after a typed `>`.
     * Returns null for self-closing tags, closing tags, `<style>` (handled by the brace/quote
     * handler, like VS Code's autoClosingPairs), or a `>` inside Go expressions / comparisons.
     */
    @JvmStatic
    fun tagToAutoClose(textBefore: String): String? {
        if (!textBefore.endsWith(">") || textBefore.endsWith("/>")) {
            return null
        }
        var searchFrom = textBefore.length - 1
        var attempt = 0
        while (attempt < 32 && searchFrom >= 0) {
            attempt++
            val lt = textBefore.lastIndexOf('<', searchFrom)
            if (lt < 0) {
                return null
            }
            searchFrom = lt - 1
            val m = OPEN_TAG_RE.matchEntire(textBefore.substring(lt)) ?: continue
            if (!attrsBalanced(m.groupValues[3])) {
                continue
            }
            val name = m.groupValues[1]
            return if (name == "style") null else name
        }
        return null
    }

    /** paths.ts `attrsBalanced`: `{}` balanced, strings closed, no bare `<`/`>` outside braces. */
    private fun attrsBalanced(attrs: String): Boolean {
        var depth = 0
        var quote: Char? = null
        var i = 0
        while (i < attrs.length) {
            val c = attrs[i]
            if (quote != null) {
                if (c == '\\' && quote != '`') {
                    i++ // skip the escaped character
                } else if (c == quote) {
                    quote = null
                }
                i++
                continue
            }
            when {
                c == '"' || c == '`' || (c == '\'' && depth > 0) -> quote = c
                c == '{' -> depth++
                c == '}' -> {
                    depth--
                    if (depth < 0) return false
                }
                depth == 0 && (c == '<' || c == '>') -> return false
            }
            i++
        }
        return depth == 0 && quote == null
    }

    private fun lastSeparatorIndex(path: String): Int {
        val slash = path.lastIndexOf('/')
        val backslash = if (IS_WINDOWS) path.lastIndexOf('\\') else -1
        return maxOf(slash, backslash)
    }

    // ---------------------------------------------------------------------------------------------
    // Tool resolution. Each function returns the absolute path of an existing executable, or null.
    // These may run `go env GOPATH` once (cached, 5 s timeout), so never call them on the EDT.

    /**
     * Resolves the `gx` binary: [explicit] setting -> `PATH` -> `$GOBIN` -> `$(go env GOPATH)/bin`
     * -> `~/go/bin` -> `<projectBasePath>/bin/gx`. An explicit bare name (e.g. the default `"gx"`)
     * is looked up through the same chain; an explicit path that does not exist resolves to null.
     */
    @JvmStatic
    fun resolveGxBinary(explicit: String?, projectBasePath: String?): String? =
        resolveGoTool("gx", explicit, projectBasePath)

    /** Resolves `gopls` like [resolveGxBinary], without the project-local `bin/` fallback. */
    @JvmStatic
    fun resolveGoplsBinary(explicit: String?): String? = resolveGoTool("gopls", explicit, null)

    /**
     * Resolves the `go` toolchain binary: `PATH` -> `$GOROOT/bin` -> common install locations
     * (`/usr/local/go/bin`, Homebrew, `C:\Program Files\Go\bin`).
     */
    @JvmStatic
    fun resolveGoBinary(): String? {
        findOnPath("go")?.let { return it }
        val dirs = buildList {
            env("GOROOT")?.let { add(File(it, "bin")) }
            if (IS_WINDOWS) {
                add(File("C:\\Program Files\\Go\\bin"))
                env("USERPROFILE")?.let { add(File(it, "go\\bin")) }
            } else {
                add(File("/usr/local/go/bin"))
                add(File("/opt/homebrew/bin"))
                add(File("/usr/local/bin"))
                add(File("/usr/bin"))
                add(File("/snap/bin"))
            }
        }
        return dirs.firstNotNullOfOrNull { executableIn(it, "go") }
    }

    private fun resolveGoTool(name: String, explicit: String?, projectBasePath: String?): String? {
        val configured = explicit?.trim().orEmpty()
        var lookupName = name
        if (configured.isNotEmpty()) {
            if (looksLikePath(configured)) {
                val f = File(expandHome(configured))
                // An explicit path that does not exist is unresolved (VS Code parity: util.ts
                // resolveGoTool); silently picking up ~/go/bin/gx would hide the misconfiguration
                // from GxMissingBinaryNotificationProvider.
                return executableFile(f)
            } else {
                lookupName = configured
            }
        }
        val candidates: Sequence<() -> String?> = sequenceOf(
            { findOnPath(lookupName) },
            { env("GOBIN")?.let { executableIn(File(it), lookupName) } },
            { goPathBinDirs().firstNotNullOfOrNull { executableIn(it, lookupName) } },
            { executableIn(File(userHome(), "go${File.separator}bin"), lookupName) },
            { projectBasePath?.takeIf { it.isNotBlank() }?.let { executableIn(File(it, "bin"), lookupName) } },
        )
        return candidates.firstNotNullOfOrNull { it() }
    }

    /** `$(go env GOPATH)` entries (falls back to `$GOPATH`), each with `/bin` appended. */
    private fun goPathBinDirs(): List<File> {
        val raw = cachedGoPath ?: queryGoPath().also { cachedGoPath = it }
        return raw.split(File.pathSeparatorChar).filter { it.isNotBlank() }.map { File(it, "bin") }
    }

    @Volatile
    private var cachedGoPath: String? = null

    private fun queryGoPath(): String {
        val go = resolveGoBinary()
        if (go != null) {
            try {
                val proc = ProcessBuilder(go, "env", "GOPATH").redirectErrorStream(false).start()
                proc.outputStream.close()
                if (proc.waitFor(5, TimeUnit.SECONDS) && proc.exitValue() == 0) {
                    val out = proc.inputStream.bufferedReader().readText().trim()
                    if (out.isNotEmpty()) return out
                } else {
                    proc.destroyForcibly()
                }
            } catch (_: Exception) {
                // fall through to the environment
            }
        }
        return env("GOPATH") ?: File(userHome(), "go").path
    }

    private fun findOnPath(name: String): String? {
        val path = env("PATH") ?: return null
        return path.split(File.pathSeparatorChar)
            .filter { it.isNotBlank() }
            .firstNotNullOfOrNull { executableIn(File(expandHome(it)), name) }
    }

    private fun executableIn(dir: File, name: String): String? {
        if (IS_WINDOWS && !name.contains('.')) {
            for (ext in listOf(".exe", ".cmd", ".bat")) {
                executableFile(File(dir, name + ext))?.let { return it }
            }
        }
        return executableFile(File(dir, name))
    }

    private fun executableFile(f: File): String? =
        if (f.isFile && f.canExecute()) f.absolutePath else null

    private fun looksLikePath(s: String): Boolean =
        s.contains('/') || s.contains('\\') || s.startsWith("~") || File(s).isAbsolute

    /** expandHome expands a leading `~` to `user.home` (FileUtil.expandUserHome is deprecated in 263). */
    @JvmStatic
    fun expandHome(p: String): String =
        if (p == "~" || p.startsWith("~/") || p.startsWith("~\\")) userHome() + p.substring(1) else p

    private fun userHome(): String = System.getProperty("user.home").orEmpty()

    /**
     * Reads an environment variable. Inside the IDE this prefers IntelliJ's shell-loaded environment
     * (on macOS, apps launched from the Dock get a minimal `PATH` otherwise).
     */
    private fun env(name: String): String? {
        val fromIde: String? = try {
            com.intellij.util.EnvironmentUtil.getValue(name)
        } catch (_: Throwable) {
            null
        }
        val v = fromIde ?: System.getenv(name)
        return v?.takeIf { it.isNotBlank() }
    }
}

// Top-level aliases so callers can use either `GxPaths.companionPaths(...)` or `companionPaths(...)`.

/** @see GxPaths.companionPaths */
fun companionPaths(path: String): CompanionPaths = GxPaths.companionPaths(path)

/** @see GxPaths.packageNameOf */
fun packageNameOf(src: String): String? = GxPaths.packageNameOf(src)

/** @see GxPaths.tagToAutoClose */
fun tagToAutoClose(textBefore: String): String? = GxPaths.tagToAutoClose(textBefore)

/** @see GxPaths.resolveGxBinary */
fun resolveGxBinary(explicit: String?, projectBasePath: String?): String? =
    GxPaths.resolveGxBinary(explicit, projectBasePath)

/** @see GxPaths.resolveGoBinary */
fun resolveGoBinary(): String? = GxPaths.resolveGoBinary()

/** @see GxPaths.resolveGoplsBinary */
fun resolveGoplsBinary(explicit: String?): String? = GxPaths.resolveGoplsBinary(explicit)
