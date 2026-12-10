# CNB CI & GitHub Mirror

This directory defines the Cloud Native Build (`cnb.cool`) pipelines for `github.com/gradii/gx` and shares its test entrypoint (`.cnb/ci.sh`) with GitHub Actions (`.github/workflows/ci.yml`).

## Shared Test Pipeline (`.cnb/test.yml` & `.github/workflows/ci.yml`)

Both CNB (`main: push` and `"**": pull_request`) and GitHub Actions run the exact same four parallel jobs via `.cnb/ci.sh` on Go 1.27:

| Job | Command | Coverage |
| --- | --- | --- |
| `Vet` | `bash .cnb/ci.sh vet` | `runtime/*.go <= 400` line cap, `go vet ./...` (default + `-tags=sigdebug`), `go mod tidy -diff` (root + `godot/`), `gx fmt -l`, `gx check`, and `gx generate` freshness |
| `Test` | `bash .cnb/ci.sh test` | Standard `CGO_ENABLED=0` tests, `-tags=sigdebug` diagnostic-guard tests, and `-race` tests |
| `Wasm` | `bash .cnb/ci.sh wasm` | Live `GOOS=js GOARCH=wasm` pure-Go core tests (default + `-tags=sigdebug`) via Node + `go_js_wasm_exec` |
| `Build` | `bash .cnb/ci.sh build` | Pure-Go `CGO_ENABLED=0` build, `GOOS=js GOARCH=wasm` build, `godot/` host module build, and `godot/examples/gallery` `-buildmode=c-shared` GDExtension library build |

Run the entire CI suite locally in one command:

```bash
bash .cnb/ci.sh all
```

When Godot 4.7 is installed locally, run the headless Godot integration & Gallery suite with:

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
