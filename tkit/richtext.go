// Package tkit provides the 1:1 native Godot 4 standard UI component toolkit
// built atop gx/runtime, gx/ui, gx/style, gx/richtext, and gx/headless.
package tkit

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/ui"
)

// TRichText renders a richtext.Doc or safe user markup string enforced through
// an explicit SanitizePolicy (defaulting to PolicySafeUserMarkup when Policy.AllowedKinds == 0).
type TRichText struct {
	Doc         runtime.In[richtext.Doc]
	Markup      runtime.In[string]
	Policy      richtext.SanitizePolicy
	Scrollable  bool
	OnLinkClick runtime.Out[schema.MetaLinkEvent]
	Mods        runtime.Mods
}

var _tviewTRichText = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "TRichText", File: "richtext.go"}

func (tr TRichText) Mount(m *runtime.Assembler) {
	ui.MountComp(m, &_tviewTRichText, tr.Mods, nil, tr.build)
}

func (tr TRichText) build(c *runtime.Ctx) runtime.View {
	pol := tr.Policy
	if pol.AllowedKinds == 0 {
		if tr.Markup.IsSet() {
			pol = richtext.PolicySafeUserMarkup()
		} else {
			pol = richtext.PolicyTrustedUI()
		}
	}
	docIn := runtime.Fn(func() richtext.Doc {
		if tr.Markup.IsSet() {
			return richtext.ParseSafeMarkup(tr.Markup.Get(), pol)
		}
		return richtext.Sanitize(tr.Doc.Get(), pol)
	})
	srt := c.Runtime()
	elem := ui.RichText().
		BindDoc(docIn).
		FitContent(!tr.Scrollable).
		ScrollActive(tr.Scrollable)
	if tr.OnLinkClick != nil {
		elem = elem.OnMetaClick(func(ev schema.MetaLinkEvent) {
			tr.OnLinkClick.Emit(srt, ev)
		})
	}
	return elem
}
