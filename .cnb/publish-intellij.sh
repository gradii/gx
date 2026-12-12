#!/usr/bin/env bash
set -euo pipefail

# Build, test, and publish the IntelliJ Platform / GoLand plugin
# (editors/intellij-gx, Marketplace ID com.gradii.gx) from the CNB pipeline.
#
#   bash .cnb/publish-intellij.sh branch   main push: publish only when gradle.properties
#                                          was newly added or its pluginVersion changed
#   bash .cnb/publish-intellij.sh tag      v* / intellij-v* tag push: publish the tag version
#
# The JetBrains Marketplace token comes from
# https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml as
# DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN (PUBLISH_TOKEN / JETBRAINS_MARKETPLACE_TOKEN are
# accepted as fallbacks). Without it the plugin is still built and tested, and
# publishPlugin is skipped cleanly (exit 0).

mode=${1:-}
case "$mode" in
  branch|tag) ;;
  *) printf 'Usage: %s branch|tag\n' "${BASH_SOURCE[0]}" >&2; exit 2 ;;
esac

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd "$script_dir/.." && pwd)
plugin_dir="$repo_root/editors/intellij-gx"
props_rel="editors/intellij-gx/gradle.properties"
cd "$repo_root"

# pluginVersion=X.Y.Z from gradle.properties content on stdin.
plugin_version() {
  sed -nE 's/^[[:space:]]*pluginVersion[[:space:]]*=[[:space:]]*([^[:space:]]+).*/\1/p' | head -n1
}

ensure_git() {
  if command -v git > /dev/null 2>&1; then
    return
  fi
  if command -v apt-get > /dev/null 2>&1; then
    echo "==> installing git to compare gradle.properties with the previous commit"
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends git ca-certificates
    return
  fi
  printf 'git is required to detect pluginVersion changes on main\n' >&2
  exit 1
}

cur_ver=$(plugin_version < "$props_rel")
if [[ -z "$cur_ver" ]]; then
  printf 'pluginVersion is missing from %s\n' "$props_rel" >&2
  exit 1
fi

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
    prev_ver=""
    if git rev-parse -q --verify "${base}^{commit}" > /dev/null; then
      if git cat-file -e "${base}:${props_rel}" 2> /dev/null; then
        prev_ver=$(git show "${base}:${props_rel}" | plugin_version)
      else
        printf '%s is new since %s.\n' "$props_rel" "$base"
      fi
    else
      printf 'Base commit %s is not reachable; treating pluginVersion as changed.\n' "$base"
    fi
    if [[ -n "$prev_ver" && "$prev_ver" == "$cur_ver" ]]; then
      printf 'pluginVersion (%s) did not change on main; skipping the IntelliJ plugin publish.\n' "$cur_ver"
      exit 0
    fi
    printf 'pluginVersion changed on main: %s -> %s\n' "${prev_ver:-<none>}" "$cur_ver"
    raw_ver="$cur_ver"
    ;;
  tag)
    raw_ver=${CNB_BRANCH:-}
    [[ -n "$raw_ver" ]] || { printf 'CNB_BRANCH is empty; no tag to publish.\n' >&2; exit 1; }
    ;;
esac

# Strip the tag prefix (intellij-v / v) and SemVer build metadata.
VER="${raw_ver#intellij-v}"
VER="${VER#v}"
VER="${VER%%+*}"
if [[ ! "$VER" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  printf 'Invalid plugin version %s (resolved %s, expected X.Y.Z[-pre])\n' "$raw_ver" "$VER" >&2
  exit 1
fi
zip="intellij-gx-${VER}.zip"
printf 'Resolved com.gradii.gx@%s (gradle.properties pluginVersion=%s)\n' "$VER" "$cur_ver"

cd "$plugin_dir"
echo "==> java -version"
java -version
bash "$script_dir/setup-gradle-mirror.sh"
echo "==> ./gradlew test buildPlugin --no-daemon -PpluginVersion=$VER"
./gradlew test buildPlugin --no-daemon -PpluginVersion="$VER"
if [[ ! -f "build/distributions/$zip" ]]; then
  printf 'Expected build/distributions/%s was not produced\n' "$zip" >&2
  ls -l build/distributions >&2 || true
  exit 1
fi
ls -l "build/distributions/$zip"
echo "==> bash scripts/verify-plugin.sh --skip-build --zip build/distributions/$zip"
bash scripts/verify-plugin.sh --skip-build --zip "build/distributions/$zip"

# Normalize the token into PUBLISH_TOKEN (build.gradle.kts publishing.token reads it),
# plus optional signing material (CERTIFICATE_CHAIN, PRIVATE_KEY, PRIVATE_KEY_PASSWORD).
export PUBLISH_TOKEN="${DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN:-${PUBLISH_TOKEN:-${JETBRAINS_MARKETPLACE_TOKEN:-}}}"
if [[ -z "$PUBLISH_TOKEN" ]]; then
  echo "DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN (or PUBLISH_TOKEN / JETBRAINS_MARKETPLACE_TOKEN) not configured in cnb.cool/gradii/secret deploy-intellij/deploy-gx.yaml; skipping publishPlugin"
  exit 0
fi
for name in CERTIFICATE_CHAIN PRIVATE_KEY PRIVATE_KEY_PASSWORD; do
  alt="JETBRAINS_${name}"
  if [[ -z "${!name:-}" && -n "${!alt:-}" ]]; then
    export "$name=${!alt}"
  fi
done

echo "==> ./gradlew publishPlugin --no-daemon -PpluginVersion=$VER"
log=$(mktemp)
set +e
./gradlew publishPlugin --no-daemon -PpluginVersion="$VER" 2>&1 | tee "$log"
status=${PIPESTATUS[0]}
set -e
if [[ $status -ne 0 ]]; then
  # A v* tag after a main version bump re-uploads a version the Marketplace already has.
  if grep -qiE 'already (exists|uploaded)|same version' "$log"; then
    printf 'com.gradii.gx@%s is already on the JetBrains Marketplace; nothing to publish.\n' "$VER"
    exit 0
  fi
  exit "$status"
fi
printf 'Published com.gradii.gx@%s to the JetBrains Marketplace (new versions go through JetBrains moderation).\n' "$VER"
