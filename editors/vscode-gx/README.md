# gx — Godot Go Signal UI (.gx)

Language support for [`github.com/gradii/gx`](https://github.com/gradii/gx) `.gx` single-file components (Go + Godot):

- 4-zone syntax highlighting (Go header, `<style>` DSL, template markup, embedded Go `{ ... }`).
- Language features from `gx lsp`: completion, hover, diagnostics with GX1001–GX1008 quick fixes, formatting, color swatches, navigation, CodeLens, and inlay hints.
- Source-level `.gx` breakpoints in Delve, both for `gxtest` unit tests and for a running Godot 4.8 window.

## Setup

1. Install the toolchain:
   ```bash
   go install github.com/gradii/gx/cmd/gx@latest   # gx generate / check / fmt / lsp
   go install golang.org/x/tools/gopls@latest       # optional: Go completion inside { ... }
   go install github.com/go-delve/delve/cmd/dlv@latest
   ```
   If `gx` is missing, the extension offers to run `go install` for you.
2. Install the [Go extension](https://marketplace.visualstudio.com/items?itemName=golang.go) (`golang.go`). Debugging goes through its `dlv dap` integration.
3. Open a folder containing `.gx` files. The client starts `gx lsp --stdio`.

The extension looks for `gx` in this order: `gx.lsp.path`, `PATH`, `$GOBIN`, `$(go env GOPATH)/bin`, then `<workspace>/bin/gx`.

### Settings

| Setting | Default | Description |
|---|---|---|
| `gx.lsp.path` | `"gx"` | `gx` binary used for `gx lsp --stdio`. |
| `gx.lsp.goplsPath` | `"gopls"` | `gopls` used by `gx lsp` for Go expressions. Without it, `gx lsp` falls back to `go/types`. |
| `gx.lsp.generateOnSave` | `true` | Regenerate `<name>_gx.go` when a valid `.gx` file is saved. Unsaved edits stay in memory. |
| `gx.lsp.args` / `gx.lsp.logFile` | `[]` / `""` | Extra server arguments, and an optional `--log=<path>`. |
| `gx.inlayHints.enabled` | `true` | Inferred types for `@for` items, `@let`, `let:` and `$event`. |
| `gx.autoCloseTags` | `true` | Typing `>` inserts `</Tag>`. |
| `gx.godot.executable` | `""` | Godot 4.8 binary. When empty, the extension tries `$GODOT_BIN`, `godot`, `godot4`, then `/Applications/Godot.app/Contents/MacOS/godot`. |
| `gx.godot.args` / `gx.godot.attachDelayMs` | `[]` / `1500` | Extra Godot arguments, and how long to wait before attaching (`go` / external `lldb`). |
| `gx.godot.lldbDapPath` | `""` | Optional `lldb-dap` path on macOS (auto-detects `PATH` and `xcrun -f lldb-dap`). |
| `gx.debug.testBuildFlags` | `"-tags=sigdebug"` | `buildFlags` for component test debugging. |

## Features

**Highlighting.** The grammar (`syntaxes/gx.tmLanguage.json`) covers four zones:
- Zone 1: the Go header. `package`, `import`, `component (u *T) Name[T any](in/model/out/slot …) state`, and `//gx:ignore GX100X`.
- Zone 2: the `<style>` DSL. `.class`, `&:hover`/`&:pressed`/`&:focus`/`&:disabled`/`&:selected`, property keys, `$surface.*`/`$text.*`/`$accent.*`/`$border.*`/`$danger`/`$success`/`$warning` tokens, `#RRGGBB[AA]` colors, durations, and numbers.
- Zone 3: template markup. Native Godot widget tags, `<Portal>`/`<PortalTemplate>`/`<PortalOutlet>`/`<slot>`, `pkg.Comp` components, `<:Slot let:v>`, the `model:`/`class:`/`raw:`/`let:`/`ref`/`@Event`/`@transition:`/`@tween:` attributes, `@if`/`@else`/`@for … of … track`/`@empty`/`@switch`/`@case`/`@default`/`@key`/`@let`, and `$event`/`$index`/`$count`/`$first`/`$last`/`$even`/`$odd`.
- Zone 4: balanced `{ … }` blocks, highlighted by VS Code's built-in `source.go` grammar.

Semantic tokens from `gx lsp` add more detail on top (native widget vs. user component, reactive props, style classes).

**Commands.** These also appear as CodeLenses above `component` declarations:
- `gx: Open Companion State` (`gx.openCompanionGo`, `Cmd/Ctrl+Alt+O`) switches between `foo.gx` and `foo.go`, and offers to create the `.go` file if it is missing.
- `gx: Open Generated AOT` (`gx.openGeneratedGo`) opens `foo_gx.go` beside the editor.
- `gx: Generate Workspace` (`gx.generateWorkspace`) runs `gx generate ./...` as a task with the `$gx` problem matcher.
- `gx: Debug Component Tests (gxtest)` (`gx.debugComponentTest`) and `gx: Launch & Attach Godot 4.8` (`gx.debugGodot48`) start debug sessions; see below.
- `gx: Restart Language Server`, `gx: Install/Update gx`, and `gx: Show Language Server Output`.

**Tasks & problem matchers.** The `gx` task type provides `generate`, `check -tests`, and `fmt -w`. Two problem matchers are included:
- `$gx` parses `file.gx:12:5: [GX1002] message`, `file.gx:12: message`, and `go build`/`go vet` output.
- `$gx-panic` matches Go panic frames that point into `.gx` files.

```jsonc
// .vscode/tasks.json
{ "version": "2.0.0", "tasks": [
  { "type": "gx", "command": "check", "problemMatcher": ["$gx"] },
  { "label": "go test", "type": "shell", "command": "go test -tags=sigdebug ./...", "problemMatcher": ["$gx", "$gx-panic"] }
] }
```

## Debugging `.gx`

`gx generate` writes `//line file.gx:N` directives into `*_gx.go`. Delve uses them to map breakpoints and stack frames back to `.gx` lines. The extension declares `"breakpoints": [{ "language": "gx" }]`, so you can set breakpoints directly in `.gx` files, for example on `@Click={u.selectSelf()}`, `{u.isActive()}`, `@if`, `@for` or `@let`.

### gxtest component tests (pure Go)

Run **Debug Component Tests** from the CodeLens or the command palette. The command:
1. saves open editors and runs `gx generate .` in the component's package;
2. starts a vscode-go session (`type: "go"`, `request: "launch"`, `mode: "test"`) on that package with `-tags=sigdebug`.

When a breakpoint hits, the `.gx` file opens at that line. The Variables panel shows `u`, `@for` items and `$event`, and Step Into (F11) continues into the companion `.go` methods. A CodeLens can pass `{"testRun": "^TestTabs$"}` to run a single test.

### Live Godot 4.8 window (c-shared GDExtension)

Add a launch configuration, or press F5 from a `.gx` file:

```jsonc
// .vscode/launch.json
{ "version": "0.2.0", "configurations": [
  {
    "type": "gx-godot",
    "request": "launch",
    "name": "gx: Launch & Attach Godot 4.8",
    "projectDir": "${workspaceFolder}/examples/gallery", // package main + graphics/project.godot
    "generate": true,
    "debugger": "auto"          // "gx-lldb-dap" on macOS, "go" (dlv dap) on Linux/Windows
  }
] }
```

When the session starts, the `gx-godot` provider:
1. runs `gx generate ./...` in `projectDir`;
2. builds the library with `CGO_ENABLED=1 go build -gcflags="all=-N -l" -buildmode=c-shared` (adding `-ldflags="-w=false -compressdwarf=false"` on macOS so Go emits full uncompressed Mach-O `.gx`/`.go` DWARF) and copies it to every target in `graphics/go.gdextension`:
   - macOS: `darwin_<arch>.dylib`, `darwin_universal.dylib`, `darwin_universal.editor.dylib`
   - Linux: `linux_<arch>.so`, `linux_<arch>.editor.so`
   - Windows: `windows_<arch>.dll`, `windows_<arch>.editor.dll`
3. on **macOS** (`"debugger": "auto"` -> `"gx-lldb-dap"`): verifies `com.apple.security.get-task-allow` on the Godot bundle (automatically caching an APFS CoW re-signed `~/Library/Caches/gx/godot-debug/Godot-Debug.app` without modifying `/Applications/Godot.app`) and launches Godot directly under Xcode's built-in `lldb-dap` (`settings set target.inline-breakpoint-strategy always`) so `.gx` and `.go` breakpoints hit from frame 0 with zero external LLDB extension required;
4. on **Linux/Windows** (`"debugger": "auto"` -> `"go"`): spawns `godot --path <projectDir>/graphics` and attaches Delve (`dlv dap`) by PID, terminating Godot automatically when the debug session ends.

## Development

```bash
cd editors/vscode-gx
pnpm install
pnpm run compile   # tsc --noEmit + esbuild -> dist/extension.js
pnpm test          # grammar/regex/contribution/tokenization/unit/bundle validation
pnpm run package   # vsce package -> vscode-gx-<version>.vsix
```

`pnpm test` (`test/validate_grammar.mjs`) checks the following:
- every grammar regex compiles with Oniguruma;
- includes resolve and the `package.json` contributions are consistent;
- the language configuration's regexes compile and its folding markers behave correctly;
- a 4-zone fixture and every `.gx` file in the gx repository tokenize to the expected scopes and end in the root state, using a stub Go grammar and, if one is installed, VS Code's real `source.go` grammar (set `GX_GO_GRAMMAR=/path/to/go.tmLanguage.json` to use a specific one);
- the pure helpers in `src/paths.ts` pass their unit tests;
- `tsc` and esbuild run clean.

## Automated Publishing (GitHub Actions)

`.github/workflows/publish-vscode.yml` builds, tests, packages, and publishes **`gradii.vscode-gx`** automatically on:
1. **Version tags**: pushing `vX.Y.Z` or `vscode-vX.Y.Z` (syncs `package.json` version, publishes to registries, and attaches `vscode-gx-X.Y.Z.vsix` to the GitHub Release).
2. **`main` version bumps**: pushing a changed `"version"` in `editors/vscode-gx/package.json` to `main`.
3. **Manual trigger (`workflow_dispatch`)**: 1-click **Run workflow** in GitHub Actions (supports optional `version`, `pre_release`, and `dry_run` inputs).

Authentication:
- **OIDC Trusted Publishing (default, zero secrets)**: uses GitHub Actions `id-token: write` + `vsce publish --oidc` bound to publisher `gradii`, repository `gradii/gx`, workflow `publish-vscode.yml`.
- **`VSCE_PAT`** *(optional fallback)*: Azure DevOps PAT (`Marketplace → Manage`), used only if explicitly set in GitHub Secrets.
- **`OVSX_PAT`** *(optional on GitHub Actions)*: Open VSX Registry token for Cursor / VSCodium / Windsurf (`https://open-vsx.org`). On CNB (`cnb.cool`), `.cnb/publish-openvsx.yml` publishes `gradii.vscode-gx` automatically on `main` version bumps and `v*` / `vscode-v*` tags using `DEPLOY_OPEN_VSX_GX_PLUGIN_TOKEN` from `https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml`.

## License

Same license as the [gx](https://github.com/gradii/gx) repository.
