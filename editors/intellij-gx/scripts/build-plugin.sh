#!/usr/bin/env bash
set -euo pipefail

# Build the distributable JetBrains Marketplace / Install-from-Disk plugin ZIP
# for editors/intellij-gx (`build/distributions/intellij-gx-<version>.zip`).
#
# Usage:
#   bash scripts/build-plugin.sh [options]
#
# Options:
#   --version <X.Y.Z>  Override pluginVersion from gradle.properties
#   -o, --out <path>   Copy the built .zip to <path> (file path or existing directory)
#   --ide <path>       Build against a specific local IDE (-PlocalIdePath=<path>)
#   --clean            Delete build/ before building
#   --test             Run headless unit & E2E tests before packaging
#   --verify           Run scripts/verify-plugin.sh on the built .zip
#   -h, --help         Show this help

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
plugin_dir=$(cd "$script_dir/.." && pwd)
cd "$plugin_dir"

version_override=""
out_target=""
local_ide=""
do_clean=false
do_test=false
do_verify=false

usage() {
  sed -n '3,17s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      [[ $# -ge 2 ]] || { printf 'error: --version requires a value\n' >&2; exit 2; }
      version_override="$2"
      shift 2
      ;;
    -o|--out)
      [[ $# -ge 2 ]] || { printf 'error: %s requires a path\n' "$1" >&2; exit 2; }
      out_target="$2"
      shift 2
      ;;
    --ide)
      [[ $# -ge 2 ]] || { printf 'error: --ide requires a path\n' >&2; exit 2; }
      local_ide="$2"
      shift 2
      ;;
    --clean)
      do_clean=true
      shift
      ;;
    --test)
      do_test=true
      shift
      ;;
    --verify)
      do_verify=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      printf 'error: unknown argument %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

# 1. Auto-resolve JDK 21+ (`JAVA_HOME`).
resolve_java() {
  if [[ -n "${JAVA_HOME:-}" && -x "$JAVA_HOME/bin/java" ]]; then
    return
  fi
  if [[ -x "/usr/libexec/java_home" ]]; then
    local jh
    jh=$(/usr/libexec/java_home -v 21 2>/dev/null || true)
    if [[ -n "$jh" && -x "$jh/bin/java" ]]; then
      export JAVA_HOME="$jh"
      return
    fi
  fi
  for candidate in \
    "/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home" \
    "/usr/local/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home"; do
    if [[ -x "$candidate/bin/java" ]]; then
      export JAVA_HOME="$candidate"
      return
    fi
  done
  if ! command -v java >/dev/null 2>&1; then
    printf 'error: JDK 21+ is required (set JAVA_HOME or install openjdk@21)\n' >&2
    exit 1
  fi
}

resolve_java

# 2. Resolve target version.
if [[ -n "$version_override" ]]; then
  plugin_version="$version_override"
else
  plugin_version=$(sed -nE 's/^[[:space:]]*pluginVersion[[:space:]]*=[[:space:]]*([^[:space:]]+).*/\1/p' gradle.properties | head -n1)
fi
if [[ -z "$plugin_version" ]]; then
  printf 'error: pluginVersion missing in %s/gradle.properties\n' "$plugin_dir" >&2
  exit 1
fi

if [[ "$do_clean" == true ]]; then
  echo "==> cleaning $plugin_dir/build"
  rm -rf "$plugin_dir/build"
fi

# 3. Assemble Gradle tasks & properties.
declare -a gradle_tasks=()
if [[ "$do_test" == true ]]; then
  gradle_tasks+=(test)
fi
gradle_tasks+=(buildPlugin)

declare -a gradle_props=(--no-daemon "-PpluginVersion=${plugin_version}")
if [[ -n "$local_ide" ]]; then
  gradle_props+=("-PlocalIdePath=${local_ide}")
fi

echo "==> ./gradlew ${gradle_tasks[*]} ${gradle_props[*]}"
./gradlew "${gradle_tasks[@]}" "${gradle_props[@]}"

zip_path="$plugin_dir/build/distributions/intellij-gx-${plugin_version}.zip"
if [[ ! -f "$zip_path" ]]; then
  printf 'error: expected plugin ZIP was not produced: %s\n' "$zip_path" >&2
  exit 1
fi

# 4. Optional verification via JetBrains intellij-plugin-verifier.
if [[ "$do_verify" == true ]]; then
  bash "$script_dir/verify-plugin.sh" --skip-build --zip "$zip_path"
fi

# 5. Optional copy to --out target.
final_path="$zip_path"
if [[ -n "$out_target" ]]; then
  if [[ -d "$out_target" ]]; then
    final_path="${out_target%/}/$(basename "$zip_path")"
  else
    mkdir -p "$(dirname "$out_target")"
    final_path="$out_target"
  fi
  cp -f "$zip_path" "$final_path"
fi

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

zip_size=$(ls -lh "$final_path" | awk '{print $5}')
zip_sha=$(sha256_of "$final_path")

printf '==> Built plugin ZIP: %s (%s)\n' "$final_path" "$zip_size"
printf '    SHA-256: %s\n' "$zip_sha"
