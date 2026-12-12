package lsp

// gopls-proxied Go expression features (completion, hover, signatureHelp,
// definition, references, inlay hints) with .gx <-> *_gx.go translation.
// New code (gx tooling).

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/gradii/gx/compiler"
)

const cursorSentinel = "gxCursor_"

// goSession is one gopls request context bound to a specific overlay snapshot.
type goSession struct {
	c        *conn
	ov       overlay
	goOff    int
	goPos    Position
	text     []byte // .gx text the overlay was generated from
	sentinel bool
}

// openGoSession syncs an overlay matching d (inserting a completion sentinel when
// the buffer is mid-keystroke) and maps the .gx cursor into Go coordinates.
func (s *server) openGoSession(ctx context.Context, d *document, off int, allowSentinel bool) (*goSession, bool) {
	if s.gopls == nil || !s.gopls.available() || !d.isGX() {
		return nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, goplsCallTimeout)
	defer cancel()
	c := s.gopls.client(cctx)
	if c == nil {
		return nil, false
	}
	text := d.text
	res, err := s.ws.compile(d)
	sentinel := false
	if err != nil && allowSentinel {
		alt := make([]byte, 0, len(text)+len(cursorSentinel))
		alt = append(append(append(alt, text[:off]...), cursorSentinel...), text[off:]...)
		if r2, e2 := s.ws.compileText(d, alt); e2 == nil {
			text, res, err, sentinel = alt, r2, nil, true
		} else {
			err = e2
		}
	}
	if err != nil || res == nil {
		s.logf("gopls session: buffer does not compile at offset %d: %v", off, err)
		return nil, false
	}
	s.gopls.updateOverlay(d.uri, text, generatedPath(d.path), res)
	ov, ok := s.gopls.overlayFor(d.uri)
	if !ok {
		return nil, false
	}
	goOff, ok := gxToGo(ov.sm, text, ov.goText, off)
	if !ok {
		return nil, false
	}
	return &goSession{c: c, ov: ov, goOff: goOff, goPos: posAt(ov.goText, goOff), text: text, sentinel: sentinel}, true
}

func (s *server) closeGoSession(d *document, gs *goSession) {
	if gs != nil && gs.sentinel {
		if cur := s.ws.get(d.uri); cur != nil {
			s.syncGopls(cur)
		}
	}
}

func (gs *goSession) call(ctx context.Context, method string, extra map[string]any, out any) error {
	params := map[string]any{
		"textDocument": TextDocumentIdentifier{URI: gs.ov.goURI},
		"position":     gs.goPos,
	}
	for k, v := range extra {
		params[k] = v
	}
	cctx, cancel := context.WithTimeout(ctx, goplsCallTimeout)
	defer cancel()
	return gs.c.call(cctx, method, params, out)
}

type goplsItem struct {
	Label               string          `json:"label"`
	Kind                int             `json:"kind"`
	Detail              string          `json:"detail"`
	Documentation       json.RawMessage `json:"documentation"`
	SortText            string          `json:"sortText"`
	FilterText          string          `json:"filterText"`
	InsertText          string          `json:"insertText"`
	InsertTextFormat    int             `json:"insertTextFormat"`
	TextEdit            json.RawMessage `json:"textEdit"`
	AdditionalTextEdits []TextEdit      `json:"additionalTextEdits"`
}

var reImportPath = regexp.MustCompile(`"([^"]+)"`)

// goCompletion proxies Go expression completion and rewrites edits into .gx.
func (s *server) goCompletion(ctx context.Context, d *document, off int) ([]CompletionItem, bool) {
	gs, ok := s.openGoSession(ctx, d, off, true)
	if !ok {
		return nil, false
	}
	defer s.closeGoSession(d, gs)
	var raw json.RawMessage
	if err := gs.call(ctx, "textDocument/completion", nil, &raw); err != nil {
		s.logf("gopls completion: %v", err)
		return nil, false
	}
	s.logf("gopls completion at %s:%d:%d -> %d bytes", gs.ov.goURI, gs.goPos.Line, gs.goPos.Character, len(raw))
	var list struct {
		Items []goplsItem `json:"items"`
	}
	if json.Unmarshal(raw, &list) != nil || list.Items == nil {
		_ = json.Unmarshal(raw, &list.Items)
	}
	var out []CompletionItem
	for _, it := range list.Items {
		if strings.HasPrefix(it.Label, "_") || strings.HasPrefix(it.Label, cursorSentinel) {
			continue // generated internals (_gx*, _b, _ctx, _lp*).
		}
		ci := CompletionItem{Label: it.Label, Kind: it.Kind, Detail: it.Detail, SortText: it.SortText,
			FilterText: it.FilterText, InsertText: it.InsertText, InsertTextFormat: it.InsertTextFormat}
		if len(it.Documentation) > 0 {
			var mc MarkupContent
			var str string
			if json.Unmarshal(it.Documentation, &mc) == nil && mc.Value != "" {
				ci.Documentation = &mc
			} else if json.Unmarshal(it.Documentation, &str) == nil && str != "" {
				ci.Documentation = &MarkupContent{Kind: "plaintext", Value: str}
			}
		}
		for _, ae := range it.AdditionalTextEdits {
			for _, m := range reImportPath.FindAllStringSubmatch(ae.NewText, -1) {
				if e, ok := importEditForGX(d, m[1]); ok {
					ci.AdditionalEdits = append(ci.AdditionalEdits, e)
				}
			}
		}
		if te := gs.mapEdit(it.TextEdit, d.text, off); te != nil {
			ci.TextEdit = te
			ci.InsertText = ""
		}
		out = append(out, ci)
	}
	return out, true
}

// mapEdit converts a gopls TextEdit / InsertReplaceEdit into a .gx TextEdit.
func (gs *goSession) mapEdit(raw json.RawMessage, gxText []byte, off int) *TextEdit {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var e struct {
		Range   *Range `json:"range"`
		Insert  *Range `json:"insert"`
		NewText string `json:"newText"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	r := e.Range
	if r == nil {
		r = e.Insert
	}
	if r == nil {
		return nil
	}
	gStart := offsetAt(gs.ov.goText, r.Start)
	gEnd := offsetAt(gs.ov.goText, r.End)
	start := max(off-(gs.goOff-gStart), 0)
	end := off
	if !gs.sentinel && gEnd > gs.goOff {
		end = min(off+(gEnd-gs.goOff), len(gxText))
	}
	if start > off {
		start = off
	}
	return &TextEdit{Range: rangeAt(gxText, start, end), NewText: e.NewText}
}

func (s *server) goHover(ctx context.Context, d *document, off int) (*Hover, bool) {
	gs, ok := s.openGoSession(ctx, d, off, false)
	if !ok {
		return nil, false
	}
	var h struct {
		Contents json.RawMessage `json:"contents"`
		Range    *Range          `json:"range"`
	}
	if err := gs.call(ctx, "textDocument/hover", nil, &h); err != nil || len(h.Contents) == 0 || string(h.Contents) == "null" {
		return nil, false
	}
	var mc MarkupContent
	if json.Unmarshal(h.Contents, &mc) != nil || mc.Value == "" {
		var str string
		if json.Unmarshal(h.Contents, &str) != nil || str == "" {
			return nil, false
		}
		mc = MarkupContent{Kind: "markdown", Value: str}
	}
	out := &Hover{Contents: mc}
	if h.Range != nil {
		if r, ok := goRangeToGX(gs.ov, *h.Range); ok {
			out.Range = &r
		}
	}
	return out, true
}

func (s *server) goSignatureHelp(ctx context.Context, d *document, off int) (any, bool) {
	gs, ok := s.openGoSession(ctx, d, off, true)
	if !ok {
		return nil, false
	}
	defer s.closeGoSession(d, gs)
	var raw json.RawMessage
	if err := gs.call(ctx, "textDocument/signatureHelp", nil, &raw); err != nil || len(raw) == 0 || string(raw) == "null" {
		return nil, false
	}
	return raw, true
}

// goLocations proxies definition/references and maps *_gx.go hits back to .gx.
func (s *server) goLocations(ctx context.Context, d *document, off int, method string, extra map[string]any) ([]Location, bool) {
	gs, ok := s.openGoSession(ctx, d, off, false)
	if !ok {
		return nil, false
	}
	var raw json.RawMessage
	if err := gs.call(ctx, method, extra, &raw); err != nil {
		return nil, false
	}
	var locs []Location
	if json.Unmarshal(raw, &locs) != nil {
		var one Location
		if json.Unmarshal(raw, &one) == nil && one.URI != "" {
			locs = []Location{one}
		}
	}
	seen := map[string]bool{}
	var out []Location
	for _, l := range locs {
		m := s.mapLocation(l)
		key := m.URI + ":" + itoa(m.Range.Start.Line) + ":" + itoa(m.Range.Start.Character)
		if !seen[key] {
			seen[key] = true
			out = append(out, m)
		}
	}
	return out, len(out) > 0
}

// goInlayHints maps gopls hints that fall inside .gx expression spans.
func (s *server) goInlayHints(ctx context.Context, d *document) []InlayHint {
	if s.gopls == nil || !s.gopls.available() {
		return nil
	}
	ov, ok := s.gopls.overlayFor(d.uri)
	if !ok || string(ov.gxText) != string(d.text) {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, goplsCallTimeout)
	defer cancel()
	c := s.gopls.client(cctx)
	if c == nil {
		return nil
	}
	var hints []struct {
		Position Position        `json:"position"`
		Label    json.RawMessage `json:"label"`
		Kind     int             `json:"kind"`
	}
	end := posAt(ov.goText, len(ov.goText))
	if err := c.call(cctx, "textDocument/inlayHint", map[string]any{
		"textDocument": TextDocumentIdentifier{URI: ov.goURI}, "range": Range{End: end}}, &hints); err != nil {
		return nil
	}
	var out []InlayHint
	for _, h := range hints {
		gxOff, ok := goToGX(ov.sm, offsetAt(ov.goText, h.Position))
		if !ok {
			continue
		}
		label := labelText(h.Label)
		if label == "" || strings.Contains(label, "_gx") {
			continue
		}
		out = append(out, InlayHint{Position: posAt(d.text, gxOff), Label: label, Kind: h.Kind})
	}
	return out
}

func labelText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	return ""
}

// isGoZone reports whether a cursor zone is an embedded Go expression.
func isGoZone(z compiler.CursorZone) bool {
	return z == compiler.ZoneGoExpr
}
