#!/usr/bin/env bash
set -euo pipefail

# Build, test, package, and publish the VS Code extension
# (editors/vscode-gx, Open VSX ID gradii.vscode-gx) to Open VSX Registry from CNB.
#
#   bash .cnb/publish-openvsx.sh branch   main push: publish only when package.json
#                                         was newly added or its identity/version changed
#   bash .cnb/publish-openvsx.sh tag      v* / vscode-v* tag push: publish the tag version
#
# The Open VSX token comes from
# https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml as
# DEPLOY_OPEN_VSX_GX_PLUGIN_TOKEN (OVSX_PAT is accepted as a fallback). Without it
# the extension is still compiled, tested, and packaged into a .vsix, and publishing
# is skipped cleanly (exit 0).

mode=${1:-}
case "$mode" in
  branch|tag) ;;
  *) printf 'Usage: %s branch|tag\n' "${BASH_SOURCE[0]}" >&2; exit 2 ;;
esac

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd "$script_dir/.." && pwd)
ext_dir="$repo_root/editors/vscode-gx"
pkg_rel="editors/vscode-gx/package.json"
pkg_path="$repo_root/$pkg_rel"
cd "$repo_root"

# Extract "<publisher>.<name>@<version>" from package.json content on stdin.
pkg_identity() {
  node -e '
    let s = "";
    process.stdin.on("data", d => (s += d)).on("end", () => {
      const p = JSON.parse(s);
      if (!p.publisher || !p.name || !p.version) process.exit(1);
      process.stdout.write(`${p.publisher}.${p.name}@${p.version}\n`);
    });
  '
}

ensure_git() {
  if command -v git > /dev/null 2>&1; then
    return
  fi
  if command -v apt-get > /dev/null 2>&1; then
    echo "==> installing git to compare package.json with the previous commit"
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends git ca-certificates
    return
  fi
  printf 'git is required to detect package.json version changes on main\n' >&2
  exit 1
}

ensure_pnpm() {
  local want_spec want_ver want_major cur_major
  want_spec=$(node -p 'require(process.argv[1]).packageManager || ""' "$pkg_path")
  want_ver="${want_spec#pnpm@}"
  want_ver="${want_ver%%+*}"
  if [[ -z "$want_ver" || "$want_ver" == "$want_spec" ]]; then
    want_ver="10"
  fi
  want_major="${want_ver%%.*}"

  if command -v pnpm > /dev/null 2>&1; then
    cur_major=$(pnpm --version 2> /dev/null | cut -d. -f1 || true)
    if [[ "$cur_major" == "$want_major" ]]; then
      return
    fi
  fi
  echo "==> installing pnpm@${want_ver}"
  npm install -g "pnpm@${want_ver}"
}

cur_id_ver=$(pkg_identity < "$pkg_path")
ext_id="${cur_id_ver%@*}"
cur_ver="${cur_id_ver#*@}"

case "$mode" in
  branch)
    if [[ "${CNB_BRANCH:-}" != main ]]; then
      printf 'This pipeline publishes main only; CNB_BRANCH=%s\n' "${CNB_BRANCH:-}" >&2
      exit 1
    fi
    ensure_git
    git config --global --add safe.directory "$repo_root" 2> /dev/null || true
    # Compare with the commit before this push (CNB_BEFORE_SHA), falling back to HEAD~1.
    base="${CNB_BEFORE_SHA:-}"
    if [[ -z "$base" || "$base" =~ ^0+$ ]]; then
      base="HEAD~1"
    fi
    if ! git rev-parse -q --verify "${base}^{commit}" > /dev/null; then
      # CNB checks out a shallow clone; deepen it so the base commit is reachable.
      git fetch --deepen=50 origin > /dev/null 2>&1 || git fetch --unshallow origin > /dev/null 2>&1 || true
    fi
    prev_id_ver=""
    if git rev-parse -q --verify "${base}^{commit}" > /dev/null; then
      if git cat-file -e "${base}:${pkg_rel}" 2> /dev/null; then
        prev_id_ver=$(git show "${base}:${pkg_rel}" | pkg_identity || true)
      else
        printf '%s is new since %s.\n' "$pkg_rel" "$base"
      fi
    else
      printf 'Base commit %s is not reachable; treating package.json version as changed.\n' "$base"
    fi
    if [[ -n "$prev_id_ver" && "$prev_id_ver" == "$cur_id_ver" ]]; then
      printf 'package.json identity (%s) did not change on main; skipping the Open VSX publish.\n' "$cur_id_ver"
      exit 0
    fi
    printf 'package.json changed on main: %s -> %s\n' "${prev_id_ver:-<none>}" "$cur_id_ver"
    raw_ver="$cur_ver"
    ;;
  tag)
    raw_ver="${CNB_BRANCH:-}"
    [[ -n "$raw_ver" ]] || { printf 'CNB_BRANCH is empty; no tag to publish.\n' >&2; exit 1; }
    ;;
esac

# Strip leading tag prefix (vscode-v / v) and SemVer build metadata.
# VS Code / Open VSX VSIX manifests require strict X.Y.Z in package.json and pass
# --pre-release when a pre-release suffix (-rc.1, -beta.1) is present.
clean_ver="${raw_ver#vscode-v}"
clean_ver="${clean_ver#v}"
clean_ver="${clean_ver%%+*}"
pre_release="false"
if [[ "$clean_ver" == *-* ]]; then
  pre_release="true"
  clean_ver="${clean_ver%%-*}"
fi
if [[ ! "$clean_ver" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'Invalid extension version %s (resolved %s, expected X.Y.Z[-pre])\n' "$raw_ver" "$clean_ver" >&2
  exit 1
fi

vsix="vscode-gx-${clean_ver}.vsix"
printf 'Resolved %s@%s (package.json version=%s, pre_release=%s)\n' "$ext_id" "$clean_ver" "$cur_ver" "$pre_release"

orig_pkg=""
cleanup() {
  if [[ -n "$orig_pkg" && -f "$orig_pkg" ]]; then
    cp "$orig_pkg" "$pkg_path"
    rm -f "$orig_pkg"
  fi
}
trap cleanup EXIT

if [[ "$clean_ver" != "$cur_ver" ]]; then
  orig_pkg=$(mktemp)
  cp "$pkg_path" "$orig_pkg"
  CLEAN_VER="$clean_ver" node -e '
    const fs = require("fs");
    const p = process.argv[1];
    const pkg = JSON.parse(fs.readFileSync(p, "utf8"));
    pkg.version = process.env.CLEAN_VER;
    fs.writeFileSync(p, JSON.stringify(pkg, null, 2) + "\n");
  ' "$pkg_path"
fi

ensure_pnpm
cd "$ext_dir"
echo "==> node $(node --version), pnpm $(pnpm --version)"
echo "==> pnpm install --frozen-lockfile"
pnpm install --frozen-lockfile
echo "==> pnpm run compile"
pnpm run compile
echo "==> pnpm test"
pnpm test

pre_args=()
if [[ "$pre_release" == "true" ]]; then
  pre_args+=(--pre-release)
fi

echo "==> pnpm exec vsce package --no-dependencies --skip-license${pre_args[*]+ ${pre_args[*]}} -o $vsix"
pnpm exec vsce package --no-dependencies --skip-license ${pre_args[@]+"${pre_args[@]}"} -o "$vsix"
if [[ ! -f "$vsix" ]]; then
  printf 'Expected %s/%s was not produced\n' "$ext_dir" "$vsix" >&2
  exit 1
fi
ls -lh "$vsix"

export OVSX_PAT="${DEPLOY_OPEN_VSX_GX_PLUGIN_TOKEN:-${OVSX_PAT:-}}"
if [[ -z "$OVSX_PAT" ]]; then
  echo "DEPLOY_OPEN_VSX_GX_PLUGIN_TOKEN (or OVSX_PAT) not configured in cnb.cool/gradii/secret deploy-intellij/deploy-gx.yaml; skipping Open VSX publish"
  exit 0
fi

echo "==> pnpm dlx ovsx@0.10.1 publish $vsix --skip-duplicate${pre_args[*]+ ${pre_args[*]}}"
log=$(mktemp)
set +e
pnpm dlx ovsx@0.10.1 publish "$vsix" --skip-duplicate ${pre_args[@]+"${pre_args[@]}"} 2>&1 | tee "$log"
status=${PIPESTATUS[0]}
set -e
if [[ $status -ne 0 ]]; then
  if grep -qiE 'already (published|exists)' "$log"; then
    rm -f "$log"
    printf '%s@%s is already on Open VSX Registry; nothing to publish.\n' "$ext_id" "$clean_ver"
    exit 0
  fi
  rm -f "$log"
  exit "$status"
fi
rm -f "$log"
printf 'Published %s@%s to Open VSX Registry (https://open-vsx.org/extension/gradii/vscode-gx).\n' "$ext_id" "$clean_ver"
