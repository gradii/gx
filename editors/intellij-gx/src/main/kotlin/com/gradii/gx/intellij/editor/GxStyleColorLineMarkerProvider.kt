package com.gradii.gx.intellij.editor

import com.gradii.gx.intellij.lang.GxTokenTypes
import com.intellij.codeInsight.daemon.GutterIconNavigationHandler
import com.intellij.codeInsight.daemon.LineMarkerInfo
import com.intellij.codeInsight.daemon.LineMarkerProvider
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.components.service
import com.intellij.openapi.editor.markup.GutterIconRenderer
import com.intellij.psi.PsiDocumentManager
import com.intellij.psi.PsiElement
import com.intellij.psi.util.PsiEditorUtil
import com.intellij.ui.ColorChooserService
import com.intellij.ui.ColorPickerListener
import com.intellij.util.ui.ColorIcon
import java.awt.Color
import java.util.Locale

/**
 * Gutter color swatches for `<style>` colors: `#RRGGBB[AA]` / `#RGB[A]` hex literals
 * (click to edit with the IDE color chooser) and built-in `$token` design tokens,
 * previewed with the gx-dark palette (`style.DarkTokens()` in `gx/style/tokens.go`).
 */
class GxStyleColorLineMarkerProvider : LineMarkerProvider {
    override fun getLineMarkerInfo(element: PsiElement): LineMarkerInfo<*>? {
        if (element.firstChild != null) return null
        return when (element.node?.elementType) {
            GxTokenTypes.HEX_COLOR -> {
                val color = parseHexColor(element.text) ?: return null
                LineMarkerInfo(
                    element,
                    element.textRange,
                    swatch(color),
                    { "${element.text} — click to choose a color" },
                    HexColorNavigationHandler,
                    GutterIconRenderer.Alignment.LEFT,
                    { "gx color ${element.text}" },
                )
            }
            GxTokenTypes.DESIGN_TOKEN -> {
                val name = element.text
                val color = DARK_TOKENS[name] ?: return null
                LineMarkerInfo(
                    element,
                    element.textRange,
                    swatch(color),
                    { "$name = ${formatHex(color, color.alpha != 255)} (gx-dark)" },
                    null,
                    GutterIconRenderer.Alignment.LEFT,
                    { "gx design token $name" },
                )
            }
            else -> null
        }
    }

    private fun swatch(color: Color) = ColorIcon(12, color, true)

    private object HexColorNavigationHandler : GutterIconNavigationHandler<PsiElement> {
        override fun navigate(e: java.awt.event.MouseEvent?, elt: PsiElement?) {
            val element = elt ?: return
            if (!element.isValid) return
            val project = element.project
            val original = element.text
            val initial = parseHexColor(original) ?: return
            val parent = e?.component ?: PsiEditorUtil.findEditor(element)?.contentComponent ?: return
            // service<T>() instead of ColorChooserService.instance: IU-251 exposes `instance` as a
            // Kotlin companion property, GO-263 as getInstance(); both are Application.getService.
            val chosen = service<ColorChooserService>().showDialog(
                project,
                parent,
                "Choose gx Color",
                initial,
                true,
                emptyList<ColorPickerListener>(),
                false,
            ) ?: return
            if (!element.isValid) return
            val file = element.containingFile ?: return
            val document = PsiDocumentManager.getInstance(project).getDocument(file) ?: return
            val withAlpha = original.length == 5 || original.length == 9 || chosen.alpha != 255
            val replacement = formatHex(chosen, withAlpha)
            val range = element.textRange
            WriteCommandAction.runWriteCommandAction(project, "Change gx Color", null, {
                document.replaceString(range.startOffset, range.endOffset, replacement)
                PsiDocumentManager.getInstance(project).commitDocument(document)
            }, file)
        }
    }

    companion object {
        /** Built-in `$token` colors resolved against `style.DarkTokens()`. */
        @JvmField
        val DARK_TOKENS: Map<String, Color> = mapOf(
            "\$surface.canvas" to Color(0x0F1117),
            "\$surface.card" to Color(0x181B24),
            "\$surface.elevated" to Color(0x202430),
            "\$surface.input" to Color(0x141720),
            "\$surface.hover" to Color(0x282D3C),
            "\$surface.active" to Color(0x32384A),
            "\$text.primary" to Color(0xF1F5F9),
            "\$text.secondary" to Color(0xCBD5E1),
            "\$text.muted" to Color(0x64748B),
            "\$text.inverse" to Color(0x0F172A),
            "\$border.subtle" to Color(0x262B38),
            "\$border.default" to Color(0x333A4B),
            "\$border.focus" to Color(0x6366F1),
            "\$accent.primary" to Color(0x6366F1),
            "\$accent.hover" to Color(0x818CF8),
            "\$success" to Color(0x22C55E),
            "\$warning" to Color(0xF59E0B),
            "\$danger" to Color(0xEF4444),
        )

        /** Parses `#RGB`, `#RGBA`, `#RRGGBB` or `#RRGGBBAA`. */
        @JvmStatic
        fun parseHexColor(text: String): Color? {
            if (!text.startsWith("#")) return null
            var hex = text.substring(1)
            if (hex.isEmpty() || !hex.all { it.isDigit() || it in 'a'..'f' || it in 'A'..'F' }) return null
            if (hex.length == 3 || hex.length == 4) hex = hex.map { "$it$it" }.joinToString("")
            return when (hex.length) {
                6 -> Color(hex.toInt(16))
                8 -> {
                    val v = hex.toLong(16)
                    Color(((v shr 24) and 0xFF).toInt(), ((v shr 16) and 0xFF).toInt(), ((v shr 8) and 0xFF).toInt(), (v and 0xFF).toInt())
                }
                else -> null
            }
        }

        @JvmStatic
        fun formatHex(c: Color, withAlpha: Boolean): String {
            val rgb = String.format(Locale.ROOT, "#%02X%02X%02X", c.red, c.green, c.blue)
            return if (withAlpha) rgb + String.format(Locale.ROOT, "%02X", c.alpha) else rgb
        }
    }
}
