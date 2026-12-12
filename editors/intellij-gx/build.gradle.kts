import org.jetbrains.intellij.platform.gradle.TestFrameworkType

plugins {
    id("java")
    id("org.jetbrains.kotlin.jvm") version "2.3.21"
    id("org.jetbrains.intellij.platform") version "2.20.1"
}

group = "com.gradii.gx"
// Override from CI with -PpluginVersion=X.Y.Z (e.g. derived from a v*/intellij-v* tag).
version = providers.gradleProperty("pluginVersion").get()

kotlin {
    jvmToolchain(21)
    compilerOptions {
        // The plugin runs on the IDE-bundled Kotlin stdlib (kotlin.stdlib.default.dependency=false).
        // sinceBuild 251 bundles stdlib 2.1, so newer stdlib APIs must not be referenced even though
        // a 2.3+ compiler is needed to read GO-263's class metadata.
        apiVersion.set(org.jetbrains.kotlin.gradle.dsl.KotlinVersion.KOTLIN_2_1)
    }
}

repositories {
    mavenCentral()
    intellijPlatform {
        defaultRepositories()
    }
}

dependencies {
    intellijPlatform {
        val localIdePath = providers.gradleProperty("localIdePath").orNull
        val localIdea = file("/Applications/IntelliJ IDEA.app")
        when {
            !localIdePath.isNullOrBlank() -> local(localIdePath)
            // IU-251.x installed locally: avoids a ~1.2 GB download for local builds.
            System.getenv("CI") == null && localIdea.exists() -> local(localIdea.absolutePath)
            else -> intellijIdeaUltimate("2025.1")
        }
        testFramework(TestFrameworkType.Platform)
    }
    testImplementation("junit:junit:4.13.2")
}

intellijPlatform {
    // No settings-searchable-options index needed; keeps buildPlugin fast and headless.
    buildSearchableOptions = false

    // No .form files and no runtime @NotNull assertions needed; IGP's instrumentCode still relies on
    // Task.getAnt(), which Gradle 9 deprecates (removal in Gradle 10).
    instrumentCode = false

    pluginConfiguration {
        id = "com.gradii.gx"
        name = "gx - Godot Go Signal UI (.gx)"
        version = providers.gradleProperty("pluginVersion")
        ideaVersion {
            sinceBuild = "251"
            untilBuild = provider { null }
        }
        vendor {
            name = "gradii"
            url = "https://github.com/gradii/gx"
        }
    }

    publishing {
        // JetBrains Marketplace token. On CNB it comes from
        // https://cnb.cool/gradii/secret/-/blob/main/deploy-intellij/deploy-gx.yaml (DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN).
        token = providers.environmentVariable("DEPLOY_INTELLIJ_GX_PLUGIN_TOKEN")
            .orElse(providers.environmentVariable("PUBLISH_TOKEN"))
            .orElse(providers.environmentVariable("JETBRAINS_MARKETPLACE_TOKEN"))
    }

    // Optional Marketplace plugin signing; signPlugin is skipped while these are unset.
    signing {
        certificateChain = providers.environmentVariable("CERTIFICATE_CHAIN")
        privateKey = providers.environmentVariable("PRIVATE_KEY")
        password = providers.environmentVariable("PRIVATE_KEY_PASSWORD")
    }
}

tasks {
    test {
        useJUnit()
        // Lets GxLexerTest locate the gx repository root (editors/intellij-gx -> ../..).
        systemProperty("gx.repoRoot", rootProject.projectDir.resolve("../..").canonicalPath)
    }
}
