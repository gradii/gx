#!/bin/sh
# Cross-platform headless Godot 4.8 test runner for gx/godot.
#
# IMPORTANT: Do NOT pass Go package paths (like `../..` or `./app`) or `-v` to
# `gd test` directly, because `gd test` forwards raw CLI args to the `godot`
# binary before `--headless` (causing Godot to treat package paths as scene
# files and open error windows!). Instead, compile the c-shared test library
# directly via `CGO_ENABLED=1 go test -c -buildmode=c-shared` and invoke
# `"$GODOT_BIN" --headless -test.v` inside `graphics/`, restoring the gallery
# c-shared library cleanly on exit.
set -eu
export GOWORK=off

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
gallery_dir=$(CDPATH= cd -- "$script_dir/../gallery" && pwd)
cd "$gallery_dir"

if [ -z "${GODOT_BIN:-}" ]; then
    if command -v godot >/dev/null 2>&1; then
        GODOT_BIN=$(command -v godot)
    elif command -v godot4 >/dev/null 2>&1; then
        GODOT_BIN=$(command -v godot4)
    elif [ -x "/Applications/Godot.app/Contents/MacOS/godot" ]; then
        GODOT_BIN="/Applications/Godot.app/Contents/MacOS/godot"
    else
        printf 'error: Godot 4.8 binary not found (set GODOT_BIN or add godot/godot4 to PATH)\n' >&2
        exit 1
    fi
fi

GOARCH=$(go env GOARCH)
OS_NAME=$(uname -s)
UNIVERSAL_LIB=""
EDITOR_LIB=""

case "$OS_NAME" in
    Darwin)
        ARCH_LIB="$gallery_dir/graphics/darwin_${GOARCH}.dylib"
        UNIVERSAL_LIB="$gallery_dir/graphics/darwin_universal.dylib"
        EDITOR_LIB="$gallery_dir/graphics/darwin_universal.editor.dylib"
        ;;
    Linux)
        ARCH_LIB="$gallery_dir/graphics/linux_${GOARCH}.so"
        EDITOR_LIB="$gallery_dir/graphics/linux_${GOARCH}.editor.so"
        ;;
    MINGW*|MSYS*|CYGWIN*)
        ARCH_LIB="$gallery_dir/graphics/windows_${GOARCH}.dll"
        EDITOR_LIB="$gallery_dir/graphics/windows_${GOARCH}.editor.dll"
        ;;
    *)
        printf 'error: unsupported host OS %s\n' "$OS_NAME" >&2
        exit 1
        ;;
esac

sync_targets() {
    if [ -n "$UNIVERSAL_LIB" ]; then
        rm -f "$UNIVERSAL_LIB"
        cp "$ARCH_LIB" "$UNIVERSAL_LIB"
    fi
    if [ -n "$EDITOR_LIB" ]; then
        rm -f "$EDITOR_LIB"
        cp "$ARCH_LIB" "$EDITOR_LIB"
    fi
}

restore_gallery() {
    test_status=$?
    trap - EXIT HUP INT TERM
    rm -f "$ARCH_LIB"
    CGO_ENABLED=1 go build -buildmode=c-shared -o "$ARCH_LIB" .
    sync_targets
    exit "$test_status"
}
trap restore_gallery EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

run_pkg_headless() {
    mod_dir="$1"
    pkg="$2"
    printf '=== gd-headless-test: %s ===\n' "$pkg"
    rm -f "$ARCH_LIB"
    (cd "$mod_dir" && CGO_ENABLED=1 go test -c -buildmode=c-shared -o "$ARCH_LIB" "$pkg")
    sync_targets
    (cd "$gallery_dir/graphics" && "$GODOT_BIN" --headless -test.v)
}

if [ "$#" -eq 0 ]; then
    run_pkg_headless "$repo_root" "github.com/gradii/gx/godot"
    run_pkg_headless "$gallery_dir" "github.com/gradii/gx/examples/gallery/app"
else
    for pkg in "$@"; do
        case "$pkg" in
            github.com/gradii/gx/examples/gallery*|./app*|./components*)
                run_pkg_headless "$gallery_dir" "$pkg"
                ;;
            *)
                run_pkg_headless "$repo_root" "$pkg"
                ;;
        esac
    done
fi
