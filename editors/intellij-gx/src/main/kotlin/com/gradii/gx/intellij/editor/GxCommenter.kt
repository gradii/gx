package com.gradii.gx.intellij.editor

import com.intellij.lang.Commenter

/** Line `//` and block `/* */` comments for `.gx` (all four zones accept both). */
class GxCommenter : Commenter {
    override fun getLineCommentPrefix(): String = "//"

    override fun getBlockCommentPrefix(): String = "/*"

    override fun getBlockCommentSuffix(): String = "*/"

    override fun getCommentedBlockCommentPrefix(): String? = null

    override fun getCommentedBlockCommentSuffix(): String? = null
}
