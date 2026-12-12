// Icons for the gx IntelliJ plugin. The SVGs are adapted from editors/vscode-gx/images/.

package com.gradii.gx.intellij

import com.intellij.openapi.util.IconLoader
import javax.swing.Icon

object GxIcons {
    /** 16x16 `.gx` file icon. IconLoader picks `/icons/gx-file_dark.svg` automatically under dark themes. */
    @JvmField
    val FILE: Icon = IconLoader.getIcon("/icons/gx-file.svg", GxIcons::class.java)
}
