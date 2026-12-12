#!/usr/bin/env bash
set -euo pipefail

# Shared CI runner used by both GitHub Actions (.github/workflows/ci.yml) and
# CNB (.cnb/test.yml) so both platforms execute the exact same verification steps.
#
# Usage:
#   bash .cnb/ci.sh vet    go vet (default + sigdebug), go mod tidy -diff, and .gx fmt/check/generate freshness
#   bash .cnb/ci.sh test   standard (CGO_ENABLED=0), -tags=sigdebug, and -race test suites
#   bash .cnb/ci.sh wasm   GOOS=js GOARCH=wasm pure-Go core test suite via go_js_wasm_exec
#   bash .cnb/ci.sh build  native pure-Go, cmd/gx CLI, WASM, godot host, and gallery c-shared builds
#   bash .cnb/ci.sh godot  headless Godot 4.8 integration tests (requires GODOT_BIN / godot in PATH)
#   bash .cnb/ci.sh intellij  JDK 21 Gradle test + buildPlugin for editors/intellij-gx (not part of all)
#   bash .cnb/ci.sh all    run vet, test, wasm, and build in order

mode=${1:-}
case "$mode" in
  vet|test|wasm|build|godot|intellij|all) ;;
  *) printf 'Usage: %s vet|test|wasm|build|godot|intellij|all\n' "${BASH_SOURCE[0]}" >&2; exit 2 ;;
esac

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd "$script_dir/.." && pwd)
cd "$repo_root"

root_gx_packages=("./tkit" "./gxtest/internal/letprobe" "./gxtest/internal/portalprobe")
gallery_gx_packages=("./examples/gallery/components" "./examples/gallery/app")

run_vet() {
  echo "==> go version"
  go version
  echo "==> verify runtime/*.go, portal/*[!_test].go, and compiler/lsp/*[!_test].go <= 400 lines"
  awk 'FNR == 1 { if (lines > 400) { printf "file exceeds 400 lines (%d): %s\n", lines, prev; bad = 1 } prev = FILENAME; lines = 0 } { lines++ } END { if (lines > 400) { printf "file exceeds 400 lines (%d): %s\n", lines, prev; bad = 1 } exit bad }' runtime/*.go portal/errors.go portal/errors_debug.go portal/portal.go portal/template_node.go portal/outlet.go portal/host_outlet.go $(ls compiler/lsp/*.go | grep -v '_test\.go$')
  echo "==> CGO_ENABLED=0 go vet ./..."
  GOWORK=off CGO_ENABLED=0 go vet ./...
  echo "==> CGO_ENABLED=0 go vet -tags=sigdebug ./..."
  GOWORK=off CGO_ENABLED=0 go vet -tags=sigdebug ./...
  echo "==> go mod tidy -diff (root)"
  GOWORK=off go mod tidy -diff
  echo "==> go vet & go mod tidy -diff (examples/gallery)"
  (cd examples/gallery && GOWORK=off CGO_ENABLED=0 go vet ./... && GOWORK=off go mod tidy -diff)
  echo "==> gx fmt -l"
  local unformatted
  unformatted=$(GOWORK=off CGO_ENABLED=0 go run ./cmd/gx fmt -l ./... "${gallery_gx_packages[@]}")
  if [[ -n "$unformatted" ]]; then
    printf 'Unformatted .gx files:\n%s\n' "$unformatted" >&2
    exit 1
  fi
  echo "==> gx check -tests (root + examples/gallery)"
  GOWORK=off CGO_ENABLED=0 go run ./cmd/gx check -tests ./...
  (cd examples/gallery && GOWORK=off CGO_ENABLED=0 go run ../../cmd/gx check -tests ./...)
  echo "==> gx generate freshness check"
  GOWORK=off CGO_ENABLED=0 go run ./cmd/gx generate "${root_gx_packages[@]}" "${gallery_gx_packages[@]}"
  git diff --exit-code -- 'tkit/*_gx.go' 'examples/gallery/components/*_gx.go' 'examples/gallery/app/*_gx.go' 'gxtest/internal/letprobe/*_gx.go' 'gxtest/internal/portalprobe/*_gx.go'
}

run_test() {
  echo "==> CGO_ENABLED=0 go test -v -count=1 ./..."
  GOWORK=off CGO_ENABLED=0 go test -v -count=1 ./...
  echo "==> CGO_ENABLED=0 go test -v -tags=sigdebug -count=1 ./..."
  GOWORK=off CGO_ENABLED=0 go test -v -tags=sigdebug -count=1 ./...
  echo "==> go test -v -race -count=1 ./..."
  GOWORK=off go test -v -race -count=1 ./...
}

ensure_node() {
  if command -v node >/dev/null 2>&1; then
    return
  fi
  if command -v apt-get >/dev/null 2>&1; then
    echo "==> installing nodejs for GOOS=js GOARCH=wasm execution"
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends nodejs
    return
  fi
  printf 'node is required to execute GOOS=js GOARCH=wasm tests\n' >&2
  exit 1
}

run_wasm() {
  ensure_node
  local goroot gopath gocache gomodcache goproxy
  goroot=$(go env GOROOT)
  gopath=$(go env GOPATH)
  gocache=$(go env GOCACHE)
  gomodcache=$(go env GOMODCACHE)
  goproxy=$(go env GOPROXY)

  local -a wasm_pkgs=()
  while IFS= read -r pkg; do
    wasm_pkgs+=("$pkg")
  done < <(GOWORK=off CGO_ENABLED=0 go list ./... | grep -v '/godot')

  echo "==> node --version"
  node --version
  echo "==> GOOS=js GOARCH=wasm go test -v -count=1 (pure-Go core packages)"
  env -i \
    HOME="$HOME" \
    PATH="$PATH" \
    GOROOT="$goroot" \
    GOPATH="$gopath" \
    GOCACHE="$gocache" \
    GOMODCACHE="$gomodcache" \
    GOPROXY="$goproxy" \
    GOWORK=off \
    GOOS=js \
    GOARCH=wasm \
    go test -v -count=1 -exec="bash ${goroot}/lib/wasm/go_js_wasm_exec" "${wasm_pkgs[@]}"

  echo "==> GOOS=js GOARCH=wasm go test -v -tags=sigdebug -count=1 (pure-Go core packages)"
  env -i \
    HOME="$HOME" \
    PATH="$PATH" \
    GOROOT="$goroot" \
    GOPATH="$gopath" \
    GOCACHE="$gocache" \
    GOMODCACHE="$gomodcache" \
    GOPROXY="$goproxy" \
    GOWORK=off \
    GOOS=js \
    GOARCH=wasm \
    go test -v -tags=sigdebug -count=1 -exec="bash ${goroot}/lib/wasm/go_js_wasm_exec" "${wasm_pkgs[@]}"
}

run_build() {
  echo "==> CGO_ENABLED=0 go build -v ./..."
  GOWORK=off CGO_ENABLED=0 go build -v ./...
  echo "==> GOOS=js GOARCH=wasm go build -v ./..."
  GOWORK=off GOOS=js GOARCH=wasm go build -v ./...
  echo "==> CGO_ENABLED=1 go build -v ./godot/..."
  GOWORK=off CGO_ENABLED=1 go build -v ./godot/...
  echo "==> CGO_ENABLED=1 go build -buildmode=c-shared examples/gallery"
  local tmp_lib
  tmp_lib=$(mktemp /tmp/gx-gallery-ci.XXXXXX.so)
  trap 'rm -f "$tmp_lib" "${tmp_lib%.so}.h"' RETURN
  (cd examples/gallery && GOWORK=off CGO_ENABLED=1 go build -buildmode=c-shared -o "$tmp_lib" .)
}

run_godot() {
  echo "==> headless Godot 4.8 integration tests"
  bash examples/scripts/gd-test.sh
}

run_intellij() {
  echo "==> java -version"
  java -version
  bash "$script_dir/setup-gradle-mirror.sh"
  echo "==> ./gradlew test buildPlugin --no-daemon (editors/intellij-gx)"
  (cd editors/intellij-gx && ./gradlew test buildPlugin --no-daemon && bash scripts/verify-plugin.sh --skip-build)
}

case "$mode" in
  vet)   run_vet ;;
  test)  run_test ;;
  wasm)  run_wasm ;;
  build) run_build ;;
  godot) run_godot ;;
  intellij) run_intellij ;;
  all)
    run_vet
    run_test
    run_wasm
    run_build
    ;;
esac
