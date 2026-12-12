#!/usr/bin/env bash
set -euo pipefail

# Official JetBrains IntelliJ Plugin Verifier runner for editors/intellij-gx
# (https://github.com/JetBrains/intellij-plugin-verifier).
#
# Usage:
#   bash scripts/verify-plugin.sh [options] [IDE_PATH ...]
#
# Options:
#   --skip-build          Reuse existing build/distributions/intellij-gx-<ver>.zip
#   --zip <path>          Explicit plugin .zip to verify (implies --skip-build)
#   --allow-internal-api  Do not fail on @ApiStatus.Internal usages (default: fail)
#   -h, --help            Show this help
#
# Environment overrides:
#   VERIFY_IDES           Colon-separated IDE installation paths
#   VERIFIER_VERSION      intellij-plugin-verifier version (default: 1.411)
#   VERIFIER_SHA256       Expected SHA-256 of verifier-cli-<ver>-all.jar
#   MAVEN_MIRROR_URL      Optional Maven mirror URL (e.g. Tencent Cloud mirror on CNB)

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
plugin_dir=$(cd "$script_dir/.." && pwd)
cd "$plugin_dir"

VERIFIER_VERSION="${VERIFIER_VERSION:-1.411}"
if [[ "$VERIFIER_VERSION" == "1.411" ]]; then
  VERIFIER_SHA256="${VERIFIER_SHA256:-d6cc1c1f17761bb5efff187f98b63fb792c7ef2a2fb9202bb5dbea05ebc02bfa}"
else
  VERIFIER_SHA256="${VERIFIER_SHA256:-}"
fi

skip_build=false
allow_internal_api=false
plugin_zip=""
declare -a cli_ides=()

usage() {
  sed -n '3,20s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --skip-build)
      skip_build=true
      shift
      ;;
    --zip)
      [[ $# -ge 2 ]] || { printf 'error: --zip requires a path\n' >&2; exit 2; }
      plugin_zip="$2"
      skip_build=true
      shift 2
      ;;
    --allow-internal-api)
      allow_internal_api=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --*)
      printf 'error: unknown option %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
    *)
      cli_ides+=("$1")
      shift
      ;;
  esac
done

# 1. Resolve JDK 21+ (`java` binary + `JAVA_HOME`).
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
    printf 'error: JDK 21+ is required (set JAVA_HOME or add java to PATH)\n' >&2
    exit 1
  fi
}

resolve_java
java_bin="${JAVA_HOME:+$JAVA_HOME/bin/}java"
[[ -x "$java_bin" ]] || java_bin=$(command -v java)

# 2. Resolve pluginVersion and build (or locate) the plugin distribution ZIP.
plugin_version=$(sed -nE 's/^[[:space:]]*pluginVersion[[:space:]]*=[[:space:]]*([^[:space:]]+).*/\1/p' gradle.properties | head -n1)
if [[ -z "$plugin_version" ]]; then
  printf 'error: pluginVersion missing in %s/gradle.properties\n' "$plugin_dir" >&2
  exit 1
fi

if [[ "$skip_build" == false ]]; then
  echo "==> building plugin distribution (./gradlew buildPlugin --no-daemon)"
  ./gradlew buildPlugin --no-daemon
fi

if [[ -z "$plugin_zip" ]]; then
  plugin_zip="$plugin_dir/build/distributions/intellij-gx-${plugin_version}.zip"
fi
if [[ ! -f "$plugin_zip" ]]; then
  printf 'error: plugin distribution ZIP not found: %s\n' "$plugin_zip" >&2
  exit 1
fi

# 3. Download & SHA-256 verify JetBrains intellij-plugin-verifier CLI JAR.
verifier_dir="$plugin_dir/build/verifier"
verifier_jar="$verifier_dir/verifier-cli-${VERIFIER_VERSION}-all.jar"
mkdir -p "$verifier_dir"

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

verify_jar_checksum() {
  [[ -f "$verifier_jar" ]] || return 1
  if [[ -z "$VERIFIER_SHA256" ]]; then
    [[ -s "$verifier_jar" ]]
    return
  fi
  local got
  got=$(sha256_of "$verifier_jar")
  [[ "$got" == "$VERIFIER_SHA256" ]]
}

if ! verify_jar_checksum; then
  rm -f "$verifier_jar"
  rel_path="org/jetbrains/intellij/plugins/verifier-cli/${VERIFIER_VERSION}/verifier-cli-${VERIFIER_VERSION}-all.jar"
  declare -a urls=()
  if [[ -n "${MAVEN_MIRROR_URL:-}" ]]; then
    urls+=("${MAVEN_MIRROR_URL%/}/$rel_path")
  fi
  urls+=(
    "https://repo1.maven.org/maven2/$rel_path"
    "https://mirrors.cloud.tencent.com/nexus/repository/maven-public/$rel_path"
    "https://packages.jetbrains.team/maven/p/intellij-plugin-verifier/intellij-plugin-verifier/$rel_path"
  )
  tmp_jar="${verifier_jar}.tmp.$$"
  trap 'rm -f "$tmp_jar"' EXIT
  downloaded=false
  for u in "${urls[@]}"; do
    echo "==> downloading verifier-cli-${VERIFIER_VERSION}-all.jar from $u"
    if curl -fsSL --retry 3 --connect-timeout 15 -o "$tmp_jar" "$u"; then
      mv "$tmp_jar" "$verifier_jar"
      if verify_jar_checksum; then
        downloaded=true
        break
      fi
      printf 'warning: checksum mismatch from %s, trying next mirror...\n' "$u" >&2
      rm -f "$verifier_jar"
    fi
  done
  if [[ "$downloaded" != true ]]; then
    printf 'error: failed to download and verify verifier-cli-%s-all.jar\n' "$VERIFIER_VERSION" >&2
    exit 1
  fi
fi

# 4. Normalize and discover target JetBrains IDE installations.
# On macOS, `.app` bundles store `product-info.json`, `build.txt`, and `lib/` under `Contents/`.
normalize_ide_dir() {
  local p="$1"
  if [[ -d "$p/Contents" && ( -f "$p/Contents/Resources/product-info.json" || -f "$p/Contents/product-info.json" || -d "$p/Contents/lib" ) ]]; then
    printf '%s\n' "$p/Contents"
  elif [[ -d "$p" && ( -f "$p/product-info.json" || -f "$p/Resources/product-info.json" || -f "$p/build.txt" ) ]]; then
    printf '%s\n' "$p"
  else
    return 1
  fi
}

declare -a ide_dirs=()
add_ide_candidate() {
  local raw="$1"
  [[ -n "$raw" && -e "$raw" ]] || return 0
  local norm
  norm=$(normalize_ide_dir "$raw" || true)
  [[ -n "$norm" ]] || return 0
  local existing
  for existing in "${ide_dirs[@]+"${ide_dirs[@]}"}"; do
    [[ "$existing" == "$norm" ]] && return 0
  done
  ide_dirs+=("$norm")
}

if [[ ${#cli_ides[@]} -gt 0 ]]; then
  for p in "${cli_ides[@]}"; do
    if ! norm=$(normalize_ide_dir "$p"); then
      printf 'error: invalid JetBrains IDE path: %s\n' "$p" >&2
      exit 2
    fi
    add_ide_candidate "$norm"
  done
elif [[ -n "${VERIFY_IDES:-}" ]]; then
  IFS=':' read -r -a env_ides <<< "$VERIFY_IDES"
  for p in "${env_ides[@]}"; do
    add_ide_candidate "$p"
  done
else
  # Local macOS / Linux IDE installations.
  for candidate in \
    "/Applications/IntelliJ IDEA.app" \
    "/Applications/IntelliJ IDEA Ultimate.app" \
    "/Applications/GoLand.app" \
    "$HOME/Applications/IntelliJ IDEA.app" \
    "$HOME/Applications/IntelliJ IDEA Ultimate.app" \
    "$HOME/Applications/GoLand.app"; do
    add_ide_candidate "$candidate"
  done

  # Fallback (e.g. CI container after `./gradlew test buildPlugin`): reuse unpacked IDE(s) from Gradle cache.
  if [[ ${#ide_dirs[@]} -eq 0 ]]; then
    gradle_home="${GRADLE_USER_HOME:-$HOME/.gradle}"
    if [[ -d "$gradle_home/caches" ]]; then
      while IFS= read -r prod_json; do
        ide_root=$(dirname "$prod_json")
        # Exclude nested plugin/jbr product-info files; real IDE roots have lib/ and plugins/.
        if [[ -d "$ide_root/lib" && -d "$ide_root/plugins" ]]; then
          add_ide_candidate "$ide_root"
        fi
      done < <(find "$gradle_home/caches" -maxdepth 7 -name "product-info.json" 2>/dev/null | sort)
    fi
  fi
fi

if [[ ${#ide_dirs[@]} -eq 0 ]]; then
  printf 'error: no JetBrains IDE installation found to verify against (pass IDE path(s) or set VERIFY_IDES)\n' >&2
  exit 1
fi

printf '==> verifying %s against %d IDE(s):\n' "$plugin_zip" "${#ide_dirs[@]}"
for d in "${ide_dirs[@]}"; do
  printf '    - %s\n' "$d"
done

# 5. Execute intellij-plugin-verifier check-plugin into a clean report directory.
reports_dir="$plugin_dir/build/reports/pluginVerifier"
rm -rf "$reports_dir"
mkdir -p "$reports_dir"

"$java_bin" -jar "$verifier_jar" check-plugin \
  -verification-reports-dir "$reports_dir" \
  "$plugin_zip" \
  "${ide_dirs[@]}"

# 6. Enforce strict verification gates across all verified IDEs.
# verifier-cli exits 0 even when compatibility or internal-API problem files are emitted,
# so inspect each IDE's generated report directory explicitly.
declare -a blocking_files=(
  "invalid-plugin.txt"
  "compatibility-problems.txt"
  "missing-dependencies.txt"
  "non-extendable-api-usages.txt"
  "override-only-api-usages.txt"
  "plugin-structure-warnings.txt"
)
if [[ "$allow_internal_api" == false ]]; then
  blocking_files+=("internal-api-usages.txt")
fi

verdict_count=0
failed=false

while IFS= read -r verdict_file; do
  verdict_count=$((verdict_count + 1))
  report_leaf=$(dirname "$verdict_file")
  ide_name=$(basename "$(dirname "$(dirname "$(dirname "$report_leaf")")")")
  verdict=$(cat "$verdict_file")
  printf '==> [%s] verdict: %s\n' "$ide_name" "$verdict"

  for bf in "${blocking_files[@]}"; do
    if [[ -s "$report_leaf/$bf" ]]; then
      printf 'ERROR: [%s] blocking issue file %s is non-empty:\n' "$ide_name" "$bf" >&2
      cat "$report_leaf/$bf" >&2
      printf '\n' >&2
      failed=true
    fi
  done
done < <(find "$reports_dir" -name "verification-verdict.txt" | sort)

if [[ "$verdict_count" -eq 0 ]]; then
  printf 'error: intellij-plugin-verifier produced no verification-verdict.txt under %s\n' "$reports_dir" >&2
  exit 1
fi

if [[ "$failed" == true ]]; then
  printf 'FAILED: IntelliJ Plugin Verifier reported blocking issues (reports: %s)\n' "$reports_dir" >&2
  exit 1
fi

printf 'PASSED: IntelliJ Plugin Verifier passed across %d IDE(s) (reports: %s)\n' "$verdict_count" "$reports_dir"
