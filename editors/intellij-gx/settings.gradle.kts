rootProject.name = "intellij-gx"

pluginManagement {
    repositories {
        gradlePluginPortal()
        mavenCentral()
    }
}

plugins {
    // Lets `jvmToolchain(21)` download a JDK 21 when none is installed locally.
    id("org.gradle.toolchains.foojay-resolver-convention") version "0.10.0"
}
