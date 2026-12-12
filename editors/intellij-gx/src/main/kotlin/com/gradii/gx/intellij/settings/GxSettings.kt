// New code: IntelliJ Platform project settings for the gx plugin (mirrors the VS Code
// `gx.lsp.*` / `gx.inlayHints.enabled` / `gx.autoCloseTags` configuration block).

package com.gradii.gx.intellij.settings

import com.gradii.gx.intellij.util.GxPaths
import com.intellij.openapi.components.PersistentStateComponent
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.State
import com.intellij.openapi.components.Storage
import com.intellij.openapi.components.service
import com.intellij.openapi.project.Project
import java.io.File

/**
 * GxSettings is the per-project gx configuration persisted in `.idea/gx.xml`.
 *
 * It also caches `gx` binary resolution: [GxPaths.resolveGxBinary] can spawn `go env GOPATH`
 * (up to ~5s), so UI-thread callers use [cachedGxBinary] and background callers use [resolveGxBinary].
 */
@Service(Service.Level.PROJECT)
@State(name = "GxSettings", storages = [Storage("gx.xml")])
class GxSettings(private val project: Project) : PersistentStateComponent<GxSettings.State> {

    /** State is the serialized settings bean (all fields need defaults for XmlSerializer). */
    data class State(
        var gxPath: String = "gx",
        var goplsPath: String = "gopls",
        var generateOnSave: Boolean = true,
        var inlayHintsEnabled: Boolean = true,
        var autoCloseTags: Boolean = true,
        var logFile: String = "",
        var extraArgs: String = "",
    )

    /** Resolution is a cached `gx` lookup result ([path] == null means "not found"). */
    data class Resolution(val path: String?)

    private class CacheEntry(val key: String, val path: String?, val atMillis: Long)

    @Volatile
    private var myState = State()

    @Volatile
    private var gxCache: CacheEntry? = null

    override fun getState(): State = myState

    override fun loadState(state: State) {
        myState = state
        invalidateBinaryCache()
    }

    /** update replaces the whole state (used by [GxConfigurable.apply]) and drops cached lookups. */
    fun update(newState: State) {
        myState = newState.copy()
        invalidateBinaryCache()
    }

    /** invalidateBinaryCache forgets the cached `gx` lookup (after install, settings change, restart). */
    fun invalidateBinaryCache() {
        gxCache = null
    }

    private fun cacheKey(): String = "${myState.gxPath}\u0000${project.basePath.orEmpty()}"

    /**
     * cachedGxBinary returns the cached lookup without touching the file system's PATH search, or null
     * when nothing usable is cached yet (safe on the EDT).
     */
    fun cachedGxBinary(): Resolution? {
        val e = gxCache ?: return null
        if (e.key != cacheKey()) return null
        if (e.path != null) {
            return if (File(e.path).canExecute()) Resolution(e.path) else null
        }
        return if (System.currentTimeMillis() - e.atMillis < NEGATIVE_TTL_MS) Resolution(null) else null
    }

    /**
     * resolveGxBinary resolves the `gx` executable via
     * `GxPaths.resolveGxBinary(state.gxPath, project.basePath)` (explicit -> PATH -> $GOBIN ->
     * $(go env GOPATH)/bin -> ~/go/bin -> <project>/bin/gx). Must NOT be called on the EDT.
     */
    fun resolveGxBinary(): String? {
        cachedGxBinary()?.let { return it.path }
        val key = cacheKey()
        val path = GxPaths.resolveGxBinary(myState.gxPath.ifBlank { "gx" }, project.basePath)
        gxCache = CacheEntry(key, path, System.currentTimeMillis())
        return path
    }

    companion object {
        /** Negative lookups are retried after this many milliseconds (user may install gx externally). */
        private const val NEGATIVE_TTL_MS = 15_000L

        fun getInstance(project: Project): GxSettings = project.service()
    }
}
