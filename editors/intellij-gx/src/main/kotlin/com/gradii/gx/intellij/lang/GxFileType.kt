package com.gradii.gx.intellij.lang

import com.gradii.gx.intellij.GxIcons
import com.intellij.openapi.fileTypes.LanguageFileType
import javax.swing.Icon

/** `.gx` file type, registered in plugin.xml via `fieldName="INSTANCE"`. */
class GxFileType private constructor() : LanguageFileType(GxLanguage) {
    override fun getName(): String = "GX Template"

    override fun getDescription(): String = "gx Godot Go Signal UI template"

    override fun getDefaultExtension(): String = "gx"

    override fun getIcon(): Icon = GxIcons.FILE

    companion object {
        @JvmField
        val INSTANCE = GxFileType()
    }
}
