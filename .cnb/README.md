# CNB CI & GitHub Mirror

This directory defines the Cloud Native Build (`cnb.cool`) pipelines for `github.com/gradii/gx` and shares its test entrypoint (`.cnb/ci.sh`) with GitHub Actions (`.github/workflows/ci.yml`).

## Shared Test Pipeline (`.cnb/test.yml` & `.github/workflows/ci.yml`)

Both CNB (`main: push` and `"**": pull_request`) and GitHub Actions run the exact same parallel jobs via `.cnb/ci.sh` (four Go 1.27 jobs plus the JDK 21 IntelliJ plugin job):

| Job | Command | Coverage |
| --- | --- | --- |
| `Vet` | `bash .cnb/ci.sh vet` | `go vet ./...` (default + `-tags=sigdebug`), `go mod tidy -diff`, `gx fmt -l`, `gx check`, and `gx generate` freshness |
| `Test` | `bash .cnb/ci.sh test` | Standard `CGO_ENABLED=0` tests, `-tags=sigdebug` diagnostic-guard tests, and `-race` tests |
| `Wasm` | `bash .cnb/ci.sh wasm` | Live `GOOS=js GOARCH=wasm` pure-Go core tests (default + `-tags=sigdebug`) via Node + `go_js_wasm_exec` |
| `Build` | `bash .cnb/ci.sh build` | Pure-Go `CGO_ENABLED=0` build, `GOOS=js GOARCH=wasm` build, `godot/` host build, and standalone `examples/gallery` `-buildmode=c-shared` GDExtension library build |
| `IntelliJ (JDK 21)` | `bash .cnb/ci.sh intellij` | `editors/intellij-gx` Gradle `./gradlew test buildPlugin --no-daemon` + `bash scripts/verify-plugin.sh --skip-build` (`JetBrains/intellij-plugin-verifier` 1.411) in `.cnb/Dockerfile.intellij` (`eclipse-temurin:21-jdk` + `golang:1.27`) against IntelliJ IDEA Ultimate 2025.1; on CNB, `MAVEN_MIRROR_URL` / `GRADLE_PLUGIN_MIRROR_URL` generate `~/.gradle/init.d/mirrors.init.gradle.kts` via `.cnb/setup-gradle-mirror.sh` to proxy Maven Central & Gradle Plugin Portal through Tencent Cloud Mirrors |

Run the entire CI suite locally in one command:

```bash
bash .cnb/ci.sh all
```

When Godot 4.8 is installed locally, run the headless Godot integration & Gallery suite with:

```bash
bash .cnb/ci.sh godot
```

## GitHub Mirror Pipeline (`.cnb/mirror.yml` & `.cnb/mirror-github.sh`)

CNB is the source of truth and mirrors `main` plus eligible version tags (`>= v0.0.1`) atomically (`--force --atomic`) to `https://github.com/gradii/gx`:

- **`main` push** -> `bash .cnb/mirror-github.sh branch`: mirrors `main` and all eligible `v*` tags.
- **`v*` tag push** -> `bash .cnb/mirror-github.sh tag`: mirrors the pushed tag immediately without moving `main`.

### Secret Configuration

`.cnb/mirror.yml` imports the shared Gradii GitHub deployment secret file:

```yaml
imports:
  - https://cnb.cool/gradii/secret/-/blob/main/deploy-github/gradii.yml
```

Add `DEPLOY_GITHUB_GRADII_GX_TOKEN` (a GitHub Personal Access Token or fine-grained token with `Contents: Read and write` permission on `gradii/gx`) to `deploy-github/gradii.yml`. If the token is absent, `.cnb/mirror-github.sh` logs a notice and skips cleanly (`exit 0`) without failing the build.

## IntelliJ Plugin Publish Pipeline (`.cnb/publish-intellij.yml` & `.cnb/publish-intellij.sh`)

CNB (not GitHub Actions) publishes the IntelliJ IDEA / GoLand plugin `editors/intellij-gx` (JetBrains Marketplace ID `com.gradii.gx`) in `.cnb/Dockerfile.intellij` (`eclipse-temurin:21-jdk` + `golang:1.27`):

- **`main` push** -> `bash .cnb/publish-intellij.sh branch`: compares `editors/intellij-gx/gradle.properties` with the commit before the push (`CNB_BEFORE_SHA`, falling back to `HEAD~1`). It publishes only when the file is new or its `pluginVersion=` changed; otherwise it exits `0` without building.
- **`v*` / `intellij-v*` tag push** -> `bash .cnb/publish-intellij.sh tag`: derives the version from `CNB_BRANCH` by stripping `intellij-v` / `v` (`v0.2.0` -> `0.2.0`, `intellij-v0.1.3-rc.1` -> `0.1.3-rc.1`).

Each run executes `./gradlew test buildPlugin --no-daemon -PpluginVersion="$VER"` and then `./gradlew publishPlugin --no-daemon -PpluginVersion="$VER"`. A version the Marketplace already has is reported and skipped.

### Secret Configuration

`.cnb/publish-intellij.yml` imports the Gradii IntelliJ deployment secret file:

```yaml
imports:
  - https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml
```

Add `DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN` (a JetBrains Marketplace Permanent Token from <https://plugins.jetbrains.com/author/me/tokens>) to `deploy-intellij/deploy-gx.yaml`, and make sure that file's `allow_slugs` covers this repository. `PUBLISH_TOKEN` and `JETBRAINS_MARKETPLACE_TOKEN` are accepted as fallbacks; the script exports the token as `PUBLISH_TOKEN` for `build.gradle.kts`. Optional signing material: `CERTIFICATE_CHAIN`, `PRIVATE_KEY`, and `PRIVATE_KEY_PASSWORD` (or the same names prefixed with `JETBRAINS_`). If the token is absent, the plugin is still built and tested, and the script prints `DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN (or PUBLISH_TOKEN / JETBRAINS_MARKETPLACE_TOKEN) not configured ...; skipping publishPlugin` and exits `0`.

The Marketplace API can only update existing plugins, so upload the first version of `com.gradii.gx` by hand at <https://plugins.jetbrains.com/plugin/add> (use `build/distributions/intellij-gx-<version>.zip`).

## Open VSX Extension Publish Pipeline (`.cnb/publish-openvsx.yml` & `.cnb/publish-openvsx.sh`)

CNB publishes the VS Code / Cursor / Windsurf / VSCodium extension `editors/vscode-gx` (Open VSX ID `gradii.vscode-gx`) to <https://open-vsx.org> using `node:22`:

- **`main` push** -> `bash .cnb/publish-openvsx.sh branch`: compares `editors/vscode-gx/package.json` with the commit before the push (`CNB_BEFORE_SHA`, falling back to `HEAD~1`). It publishes only when the file is new or `<publisher>.<name>@<version>` changed; otherwise it exits `0` without building.
- **`v*` / `vscode-v*` tag push** -> `bash .cnb/publish-openvsx.sh tag`: derives the version from `CNB_BRANCH` by stripping `vscode-v` / `v` (`v0.2.0` -> `0.2.0`, `vscode-v0.1.3-rc.1` -> `0.1.3` with `--pre-release`).

Each run executes `pnpm install --frozen-lockfile`, `pnpm run compile`, `pnpm test`, packages `vscode-gx-<version>.vsix` via `vsce package`, and publishes via `ovsx publish --skip-duplicate`.

### Secret Configuration

`.cnb/publish-openvsx.yml` imports the shared Gradii plugin deployment secret file:

```yaml
imports:
  - https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml
```

Add `DEPLOY_OPEN_VSX_GX_PLUGIN_TOKEN` (an Open VSX Access Token from <https://open-vsx.org/user-settings/tokens> with ownership of the `gradii` namespace) to `deploy-intellij/deploy-gx.yaml`. `OVSX_PAT` is accepted as a fallback; the script exports the token as `OVSX_PAT` for `ovsx publish`. If the token is absent, the `.vsix` is still built, tested, and packaged, and the script logs a notice and exits `0`.
