#!/bin/sh
# Headless Godot 4.7 test runner for gx/godot.
#
# IMPORTANT: Do NOT pass Go package paths (like `../..` or `./app`) or `-v` to
# `gd test` directly, because `gd test` forwards raw CLI args to the `godot`
# binary before `--headless` (causing Godot to treat package paths as scene
# files and open error windows!). Instead, compile the c-shared test dylib directly
# with `go test -c -buildmode=c-shared` and invoke `godot --headless --path ./graphics`,
# then restore the gallery c-shared dylib cleanly via `go build -buildmode=c-shared`.
set -eu

gallery_dir=$(CDPATH= cd -- "$(dirname -- "$0")/../examples/gallery" && pwd)
cd "$gallery_dir"

GODOT_BIN=${GODOT_BIN:-/Applications/Godot.app/Contents/MacOS/godot}
DYLIB="$gallery_dir/graphics/darwin_universal.dylib"
ARCH_DYLIB="$gallery_dir/graphics/darwin_$(go env GOARCH).dylib"

restore_gallery() {
    test_status=$?
    trap - EXIT HUP INT TERM
    CGO_ENABLED=1 go build -buildmode=c-shared -o "$ARCH_DYLIB" .
    cp -f "$ARCH_DYLIB" "$DYLIB"
    exit "$test_status"
}
trap restore_gallery EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

run_pkg_headless() {
    pkg="$1"
    printf '=== gd-headless-test: %s ===\n' "$pkg"
    CGO_ENABLED=1 go test -c -buildmode=c-shared -o "$ARCH_DYLIB" "$pkg"
    cp -f "$ARCH_DYLIB" "$DYLIB"
    (cd "$gallery_dir/graphics" && "$GODOT_BIN" --headless -test.v)
}

if [ "$#" -eq 0 ]; then
    run_pkg_headless "github.com/gradii/gx/godot"
    run_pkg_headless "github.com/gradii/gx/godot/examples/gallery/app"
else
    for pkg in "$@"; do
        run_pkg_headless "$pkg"
    done
fi
