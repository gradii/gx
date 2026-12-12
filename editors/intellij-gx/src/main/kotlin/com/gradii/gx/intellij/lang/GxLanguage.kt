package com.gradii.gx.intellij.lang

import com.intellij.lang.Language

/** The `.gx` (Godot Go Signal UI template) language. */
object GxLanguage : Language("GX") {
    private fun readResolve(): Any = GxLanguage

    override fun getDisplayName(): String = "gx"

    override fun isCaseSensitive(): Boolean = true
}
