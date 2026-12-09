package tkit

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/ui"
)

// TRichText renders a richtext.Doc or safe user markup string enforced through
// an explicit SanitizePolicy (defaulting to PolicySafeUserMarkup when Policy.AllowedKinds == 0).
type TRichText struct {
	Doc         rt.In[richtext.Doc]
	Markup      rt.In[string]
	Policy      richtext.SanitizePolicy
	Scrollable  bool
	OnLinkClick rt.Out[schema.MetaLinkEvent]
	Mods        rt.Mods
}

func (tr TRichText) Mount(m *rt.Assembler) {
	ui.MountComp(m, "TRichText", tr.Mods, nil, tr.build)
}

func (tr TRichText) build(c *rt.Ctx) rt.View {
	pol := tr.Policy
	if pol.AllowedKinds == 0 {
		if tr.Markup.IsSet() {
			pol = richtext.PolicySafeUserMarkup()
		} else {
			pol = richtext.PolicyTrustedUI()
		}
	}
	docIn := rt.Fn(func() richtext.Doc {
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
