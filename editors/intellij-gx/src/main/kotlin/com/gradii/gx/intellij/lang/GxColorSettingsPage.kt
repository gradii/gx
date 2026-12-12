package com.gradii.gx.intellij.lang

import com.gradii.gx.intellij.GxIcons
import com.gradii.gx.intellij.lang.GxSyntaxHighlighter as H
import com.intellij.openapi.editor.colors.TextAttributesKey
import com.intellij.openapi.fileTypes.SyntaxHighlighter
import com.intellij.openapi.options.colors.AttributesDescriptor
import com.intellij.openapi.options.colors.ColorDescriptor
import com.intellij.openapi.options.colors.ColorSettingsPage
import javax.swing.Icon

/** Settings → Editor → Color Scheme → gx. */
class GxColorSettingsPage : ColorSettingsPage {
    override fun getIcon(): Icon = GxIcons.FILE

    override fun getHighlighter(): SyntaxHighlighter = H()

    override fun getDemoText(): String = DEMO

    override fun getAdditionalHighlightingTagToDescriptorMap(): Map<String, TextAttributesKey>? = null

    override fun getAttributeDescriptors(): Array<AttributesDescriptor> = DESCRIPTORS

    override fun getColorDescriptors(): Array<ColorDescriptor> = ColorDescriptor.EMPTY_ARRAY

    override fun getDisplayName(): String = "gx"

    companion object {
        private val DESCRIPTORS = arrayOf(
            AttributesDescriptor("Comments//Line comment", H.LINE_COMMENT),
            AttributesDescriptor("Comments//Block comment", H.BLOCK_COMMENT),
            AttributesDescriptor("Comments//gx:ignore directive", H.IGNORE_DIRECTIVE),
            AttributesDescriptor("Comments//Rule code (GX1002)", H.RULE_CODE),

            AttributesDescriptor("Literals//String", H.STRING),
            AttributesDescriptor("Literals//Number", H.NUMBER),
            AttributesDescriptor("Literals//Duration", H.DURATION),
            AttributesDescriptor("Literals//Boolean", H.BOOLEAN),

            AttributesDescriptor("Braces and Operators//Operator", H.OPERATOR),
            AttributesDescriptor("Braces and Operators//Parentheses", H.PARENTHESES),
            AttributesDescriptor("Braces and Operators//Brackets", H.BRACKETS),
            AttributesDescriptor("Braces and Operators//Go braces", H.BRACES),
            AttributesDescriptor("Braces and Operators//Template block braces", H.BLOCK_BRACES),
            AttributesDescriptor("Braces and Operators//Expression braces", H.EXPR_BRACES),
            AttributesDescriptor("Braces and Operators//Comma", H.COMMA),
            AttributesDescriptor("Braces and Operators//Dot", H.DOT),
            AttributesDescriptor("Braces and Operators//Semicolon", H.SEMICOLON),

            AttributesDescriptor("Header//component keyword", H.COMPONENT_KEYWORD),
            AttributesDescriptor("Header//Component name", H.COMPONENT_NAME),
            AttributesDescriptor("Header//Package name", H.PACKAGE_NAME),
            AttributesDescriptor("Header//Parameter modifier (in, model, out, slot)", H.PARAM_MODIFIER),
            AttributesDescriptor("Header//Parameter name", H.PARAM_NAME),
            AttributesDescriptor("Header//Output event name", H.EVENT_NAME),
            AttributesDescriptor("Header//Slot name", H.SLOT_NAME),
            AttributesDescriptor("Header//state keyword", H.STATE_KEYWORD),

            AttributesDescriptor("Style//style tag", H.STYLE_TAG),
            AttributesDescriptor("Style//Class selector", H.STYLE_SELECTOR),
            AttributesDescriptor("Style//Nesting (&)", H.STYLE_NESTING),
            AttributesDescriptor("Style//Pseudo-state", H.STYLE_PSEUDO),
            AttributesDescriptor("Style//Property", H.STYLE_PROPERTY),
            AttributesDescriptor("Style//Custom property", H.STYLE_PROPERTY_CUSTOM),
            AttributesDescriptor("Style//Design token", H.DESIGN_TOKEN),
            AttributesDescriptor("Style//Hex color", H.HEX_COLOR),
            AttributesDescriptor("Style//Invalid color", H.INVALID_COLOR),
            AttributesDescriptor("Style//Value keyword", H.STYLE_VALUE_KEYWORD),

            AttributesDescriptor("Markup//Tag delimiter", H.TAG_DELIMITER),
            AttributesDescriptor("Markup//Native widget tag", H.WIDGET_TAG),
            AttributesDescriptor("Markup//Structural tag (Portal, slot)", H.STRUCTURAL_TAG),
            AttributesDescriptor("Markup//Component tag", H.COMPONENT_TAG),
            AttributesDescriptor("Markup//Tag namespace", H.TAG_NAMESPACE),
            AttributesDescriptor("Markup//Named slot tag", H.SLOT_TAG_NAME),
            AttributesDescriptor("Markup//Attribute name", H.ATTR_NAME),
            AttributesDescriptor("Markup//Attribute prefix (model:, class:, raw:, let:)", H.ATTR_PREFIX),
            AttributesDescriptor("Markup//ref", H.ATTR_REF),
            AttributesDescriptor("Markup//Event attribute (@Event)", H.EVENT_ATTR),
            AttributesDescriptor("Markup//Animation attribute (@tween, @transition)", H.ANIMATION_ATTR),
            AttributesDescriptor("Markup//Unquoted attribute value", H.ATTR_VALUE),
            AttributesDescriptor("Markup//Directive (@if, @for, ...)", H.DIRECTIVE),
            AttributesDescriptor("Markup//Directive keyword (of, track)", H.DIRECTIVE_KEYWORD),
            AttributesDescriptor("Markup//Implicit variable (\$event, \$index)", H.IMPLICIT_VAR),
            AttributesDescriptor("Markup//Local variable", H.LOCAL_VAR),
            AttributesDescriptor("Markup//Text", H.TEXT),

            AttributesDescriptor("Go//Keyword", H.GO_KEYWORD),
            AttributesDescriptor("Go//Built-in type", H.GO_TYPE),
            AttributesDescriptor("Go//Constant (true, false, nil)", H.GO_CONSTANT),
            AttributesDescriptor("Go//Function call", H.FUNCTION_CALL),
            AttributesDescriptor("Go//Identifier", H.IDENTIFIER),

            AttributesDescriptor("Bad character", H.BAD_CHARACTER),
        )

        private val DEMO = """
            // reactor_card.gx: all four .gx zones
            package hud

            import (
            	"fmt"
            	tk "github.com/gradii/gx/tkit"
            )

            /* ReactorCard renders a reactor gauge. */
            component (u *ReactorCard) ReactorCard(
            	in Title: string = "Reactor",
            	model Level: float64 = 50.0,
            	out Vented(level float64),
            	slot Footer,
            ) state {
            	<style>
            		.card {
            			padding: 12 16;
            			radius: 8;
            			bg: ${'$'}surface.card;
            			border: 1 ${'$'}border.default;
            			shadow: 0 2 8 #00000080;
            			&:hover { border-color: ${'$'}accent.primary; }
            			&:pressed { bg: #1E2230; }
            		}
            		.danger { color: ${'$'}danger; glow: #zz; }
            	</style>

            	@let isDanger = u.Level.Get() >= 85.0
            	<Panel class="card" class:danger={isDanger} expand="h">
            		<VBox gap=8>
            			<Label text={fmt.Sprintf("%s: %.0f%%", u.Title.Get(), u.Level.Get())} />
            			<HSlider model:Value={u.Level} minValue=0 maxValue=100 @tween:value="180ms" />
            			@if isDanger {
            				<Button label="Vent" @transition:fade=140ms @Click={u.vent()} ref={&u.btn} />
            			} @else {
            				<Label text="ok" />
            			}
            			@for (item of u.items(); track item.ID) {
            				<tk.TButton Label={item.Title} @KeyDown={u.onKey(${'$'}event, ${'$'}index)} />
            			} @empty {
            				<Label text="none" />
            			}
            			<tk.TTabs model:Active={u.tab}>
            				<:Bar let:ctx>
            					<Label text={ctx.Name} />
            				</:Bar>
            			</tk.TTabs>
            			<Portal layer="modal">
            				<StatCard @Saved={func(v int) { u.save(v) }} hidden={u.Footer == nil} />
            			</Portal>
            			//gx:ignore GX1002
            			<slot name="Footer" />
            		</VBox>
            	</Panel>
            }
        """.trimIndent()
    }
}
