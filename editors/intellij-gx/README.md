# gx - Godot Go Signal UI (.gx) for JetBrains IDEs

IntelliJ Platform plugin (GoLand, IntelliJ IDEA Ultimate, and the other commercial JetBrains IDEs that ship the LSP API) for [`github.com/gradii/gx`](https://github.com/gradii/gx) `.gx` single-file components (Go + Godot 4.8). It is the JetBrains counterpart of [`editors/vscode-gx`](../vscode-gx).

- 4-zone syntax highlighting: the Go header, the `<style>` DSL, template markup, and embedded Go `{ ... }`. Colors can be changed under **Settings | Editor | Color Scheme | gx**.
- Language features from `gx lsp --stdio` via the IntelliJ LSP API: completion, hover, diagnostics with GX1001–GX1008 quick fixes, formatting, navigation, and color swatches.
- Brace matching, folding, `//` and `/* */` comments, auto-closing tags (typing `>` inserts `</Tag>`), and gutter color swatches inside `<style>`.
- **Tools | gx** (also in the editor context menu):
  - **Open Companion State** (`Ctrl+Alt+Shift+O` / `⌘⌥⇧O`) switches between `foo.gx` and `foo.go`. VS Code's `Ctrl/Cmd+Alt+O` is not used because JetBrains keymaps already bind it to Optimize Imports / Go to Symbol. You can rebind it under **Settings | Keymap**.
  - **Open Generated AOT** opens `foo_gx.go`.
  - **Generate Workspace** runs `gx generate ./...`.
  - **Restart Language Server** restarts `gx lsp`.

> [!NOTE]
> Requirements: build 251 (2025.1) or later, in an IDE that includes `com.intellij.modules.ultimate`. That covers GoLand and IntelliJ IDEA Ultimate; Community editions don't ship the LSP API. The plugin has no custom debug adapter. To debug `.gx` code, use GoLand's Go debugger: `gx generate` writes `//line file.gx:N` directives, so Delve reports `.gx` positions.

## Setup

1. Install the toolchain:
   ```bash
   go install github.com/gradii/gx/cmd/gx@latest   # gx generate / check / fmt / lsp
   go install golang.org/x/tools/gopls@latest       # optional: Go completion inside { ... }
   ```
2. Install the plugin. Use **Settings | Plugins | Marketplace** and search for "gx - Godot Go Signal UI", or use **Install Plugin from Disk…** with `build/distributions/intellij-gx-<version>.zip`.
3. Open a project that contains `.gx` files. The plugin starts `gx lsp --stdio`. If `gx` can't be found, an editor banner offers to install it.

The plugin looks for `gx` in this order:
1. the path set in **Settings | Languages & Frameworks | gx**;
2. `PATH` (on macOS, the IDE's shell-loaded environment);
3. `$GOBIN`;
4. `$(go env GOPATH)/bin`;
5. `~/go/bin`;
6. `<project>/bin/gx`.

`gopls` is resolved the same way, except for the last step.

## Development

Requires JDK 21. The wrapper pins Gradle 9.9.4 (IntelliJ Platform Gradle Plugin 2.20.1, Kotlin 2.3.21 with
`apiVersion = 2.1` so the plugin runs on IU-251's bundled stdlib).

```bash
cd editors/intellij-gx
./gradlew test                 # GxPathsTest, GxLexerTest, GxPlatformEditorTest, GxLspAndActionsTest (headless)
bash scripts/build-plugin.sh   # -> build/distributions/intellij-gx-0.1.2.zip (auto-detects JDK 21)
bash scripts/verify-plugin.sh  # JetBrains intellij-plugin-verifier 1.411 against installed / cached IDEs
./gradlew runIde               # sandbox IDE with the plugin installed
```

Which IDE the build compiles and tests against:

| Condition | Target platform |
|---|---|
| `-PlocalIdePath=/path/to/IDE.app` (or `localIdePath=` in `gradle.properties`) | that local IDE, e.g. `/Applications/GoLand.app` |
| not on CI (`$CI` unset) and `/Applications/IntelliJ IDEA.app` exists | the local IntelliJ IDEA (no download) |
| otherwise (CI) | IntelliJ IDEA Ultimate 2025.1, downloaded |

The suite is verified against both IU-251 (2025.1.4) and GO-263 (GoLand 2026.3.1). When you switch
`-PlocalIdePath` between IDEs, delete `build/` first so no class compiled against the other IDE's API is reused.

Override the plugin version with `-PpluginVersion=X.Y.Z` (the default is `pluginVersion` in `gradle.properties`).

### Layout

| Path | Contents |
|---|---|
| `src/main/resources/META-INF/plugin.xml` | plugin descriptor: extensions, listeners, actions |
| `src/main/kotlin/.../lang` | file type, lexer, parser definition, highlighter, color settings |
| `src/main/kotlin/.../editor` | commenter, brace matcher, folding, auto-close tags, style color gutter |
| `src/main/kotlin/.../settings` | project settings service and configurable |
| `src/main/kotlin/.../lsp` | `gx lsp` server support, missing-binary banner, VFS refresh on save |
| `src/main/kotlin/.../actions` | Tools &#124; gx actions |
| `src/main/kotlin/.../util/GxPaths.kt` | pure helpers ported from `vscode-gx/src/paths.ts` and gx/go/gopls resolution |
| `scripts/build-plugin.sh` | builds `build/distributions/intellij-gx-<version>.zip` (supports `--version`, `--out`, `--ide`, `--clean`, `--test`, `--verify`) |
| `scripts/verify-plugin.sh` | standalone [JetBrains IntelliJ Plugin Verifier](https://github.com/JetBrains/intellij-plugin-verifier) (`verifier-cli-1.411-all.jar`) runner enforcing zero compatibility or internal-API issues |

## Publishing

The plugin is published to the JetBrains Marketplace from CNB (cnb.cool), not GitHub Actions. The pipeline is `.cnb/publish-intellij.yml`, included from `.cnb.yml`. It runs `./gradlew test buildPlugin -PpluginVersion=$VER` and then `./gradlew publishPlugin`:
- on `v*` / `intellij-v*` tag pushes, where `VER` is the tag without its `intellij-v` / `v` prefix;
- on pushes to `main` that change `pluginVersion=` in `gradle.properties`. Other pushes exit early.

Secrets are imported from [`https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml`](https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml):
- `DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN`: the JetBrains Marketplace token. `build.gradle.kts` checks `DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN`, then `PUBLISH_TOKEN`, then `JETBRAINS_MARKETPLACE_TOKEN`. If none is set, the publish step is skipped with a notice.
- Optional: `CERTIFICATE_CHAIN`, `PRIVATE_KEY`, and `PRIVATE_KEY_PASSWORD` for plugin signing.

The Marketplace requires the first release of `com.gradii.gx` to be uploaded by hand. After that, `publishPlugin` can push updates.

## License

Same license as the [gx](https://github.com/gradii/gx) repository.
