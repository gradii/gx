#!/usr/bin/env bash
set -euo pipefail

# Writes a global Gradle init script ($GRADLE_USER_HOME/init.d/mirrors.init.gradle.kts,
# default ~/.gradle/init.d/mirrors.init.gradle.kts) when MAVEN_MIRROR_URL or
# GRADLE_PLUGIN_MIRROR_URL is set in the CI environment.
#
# Kept purely in CI so editors/intellij-gx/*.gradle.kts stays 100% standard upstream Gradle.

gradle_home="${GRADLE_USER_HOME:-$HOME/.gradle}"
init_dir="$gradle_home/init.d"
init_file="$init_dir/mirrors.init.gradle.kts"

if [[ -z "${MAVEN_MIRROR_URL:-}" && -z "${GRADLE_PLUGIN_MIRROR_URL:-}" ]]; then
  rm -f "$init_file"
  exit 0
fi

mkdir -p "$init_dir"
cat > "$init_file" <<'EOF'
// Global CI Gradle repository mirror config driven by environment variables:
//   MAVEN_MIRROR_URL          replaces Maven Central & Google Maven
//   GRADLE_PLUGIN_MIRROR_URL  replaces Gradle Plugin Portal (falls back to MAVEN_MIRROR_URL)

val mavenMirror = System.getenv("MAVEN_MIRROR_URL")?.takeIf { it.isNotBlank() }
val pluginMirror = System.getenv("GRADLE_PLUGIN_MIRROR_URL")?.takeIf { it.isNotBlank() } ?: mavenMirror

fun org.gradle.api.artifacts.dsl.RepositoryHandler.applyEnvMirrors() {
    if (mavenMirror == null && pluginMirror == null) return
    all {
        if (this is MavenArtifactRepository) {
            val raw = url.toString().trimEnd('/')
            when {
                pluginMirror != null && (
                    raw.equals("https://plugins.gradle.org/m2", ignoreCase = true) ||
                        raw.equals("http://plugins.gradle.org/m2", ignoreCase = true)
                    ) -> setUrl(uri(pluginMirror))

                mavenMirror != null && (
                    raw.equals("https://repo.maven.apache.org/maven2", ignoreCase = true) ||
                        raw.equals("http://repo.maven.apache.org/maven2", ignoreCase = true) ||
                        raw.equals("https://repo1.maven.org/maven2", ignoreCase = true) ||
                        raw.equals("http://repo1.maven.org/maven2", ignoreCase = true) ||
                        raw.equals("https://dl.google.com/dl/android/maven2", ignoreCase = true) ||
                        raw.equals("https://maven.google.com", ignoreCase = true)
                    ) -> setUrl(uri(mavenMirror))
            }
        }
    }
}

beforeSettings {
    pluginManagement.repositories.applyEnvMirrors()
    buildscript.repositories.applyEnvMirrors()
    dependencyResolutionManagement.repositories.applyEnvMirrors()
}

allprojects {
    buildscript.repositories.applyEnvMirrors()
    repositories.applyEnvMirrors()
}
EOF

printf '==> configured global Gradle mirror in %s (MAVEN_MIRROR_URL=%s, GRADLE_PLUGIN_MIRROR_URL=%s)\n' \
  "$init_file" "${MAVEN_MIRROR_URL:-<unset>}" "${GRADLE_PLUGIN_MIRROR_URL:-<unset>}"
