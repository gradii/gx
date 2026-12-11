package compiler

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/scanner"
	"go/token"
	"strings"
)

type watchLetKind uint8

const (
	watchLetStackLocal watchLetKind = iota
	watchLetFromComputed
	watchLetLiveSync
)

type watchLetDecl struct {
	kind     watchLetKind
	goVar    string
	typeExpr string
	expr     string
	sigVar   string
	line     int
}

type blockLetPlan struct {
	node         *LetNode
	depth        int
	goWatchVar   string
	deps         []*blockLetPlan
	captured     bool
	usedInWatch  bool
	inferredType string
	hasType      bool
	explicitType string
}

type identSpan struct {
	name string
	off  int
	end  int
}

// scanGoVarIdents uses Go's stdlib go/scanner to locate variable-reference identifier
// spans in a Go expression (skipping string/char/raw literals, comments, selector fields
// `obj.Field`, `func Name`, and struct composite literal field keys `MyStruct{Field: v}`,
// while preserving map literal variable keys `map[K]V{keyVar: v}` and slice bounds `s[lo:hi]`).
func scanGoVarIdents(expr string) []identSpan {
	if strings.TrimSpace(expr) == "" {
		return nil
	}
	type rawTok struct {
		tok token.Token
		lit string
		off int
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(expr))
	var sc scanner.Scanner
	sc.Init(file, []byte(expr), func(_ token.Position, _ string) {}, 0)

	var toks []rawTok
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			continue
		}
		off := file.Offset(pos)
		if lit == "" {
			lit = tok.String()
		}
		toks = append(toks, rawTok{tok: tok, lit: lit, off: off})
	}

	type braceFrame struct {
		tok   token.Token
		isMap bool
	}
	var stack []braceFrame
	var spans []identSpan

	isPartOfMapTypeBeforeBrace := func(braceIdx int) bool {
		bDepth := 0
		for j := braceIdx - 1; j >= 0; j-- {
			switch toks[j].tok {
			case token.RBRACK:
				bDepth++
			case token.LBRACK:
				if bDepth > 0 {
					bDepth--
					if bDepth == 0 && j > 0 && toks[j-1].tok == token.MAP {
						return true
					}
				} else {
					return false
				}
			case token.IDENT, token.PERIOD, token.MUL, token.INTERFACE, token.STRUCT, token.CHAN, token.ARROW:
				// valid part of map value type
			default:
				if bDepth == 0 {
					return false
				}
			}
		}
		return false
	}

	for i, tk := range toks {
		switch tk.tok {
		case token.LPAREN, token.LBRACK:
			stack = append(stack, braceFrame{tok: tk.tok})
			continue
		case token.LBRACE:
			stack = append(stack, braceFrame{tok: token.LBRACE, isMap: isPartOfMapTypeBeforeBrace(i)})
			continue
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}

		if tk.tok != token.IDENT {
			continue
		}
		// Skip field/method selector `x.Name` and `func Name`
		if i > 0 && (toks[i-1].tok == token.PERIOD || toks[i-1].tok == token.FUNC) {
			continue
		}
		// Skip struct literal field key `MyStruct{Field: val}` (innermost delimiter is non-map '{' followed by ':').
		if i+1 < len(toks) && toks[i+1].tok == token.COLON && len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.tok == token.LBRACE && !top.isMap {
				continue
			}
		}
		spans = append(spans, identSpan{
			name: tk.lit,
			off:  tk.off,
			end:  tk.off + len(tk.lit),
		})
	}
	return spans
}

func rewriteLetIdents(expr string, replMap map[string]string) string {
	if len(replMap) == 0 || strings.TrimSpace(expr) == "" {
		return expr
	}
	anyCandidate := false
	for k := range replMap {
		if strings.Contains(expr, k) {
			anyCandidate = true
			break
		}
	}
	if !anyCandidate {
		return expr
	}
	spans := scanGoVarIdents(expr)
	if len(spans) == 0 {
		return expr
	}
	var out strings.Builder
	cursor := 0
	replaced := false
	for _, sp := range spans {
		repl, ok := replMap[sp.name]
		if !ok {
			continue
		}
		out.WriteString(expr[cursor:sp.off])
		out.WriteString(repl)
		cursor = sp.end
		replaced = true
	}
	if !replaced {
		return expr
	}
	out.WriteString(expr[cursor:])
	return out.String()
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]string, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]bool, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func clonePlanMap(src map[string]*blockLetPlan) map[string]*blockLetPlan {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]*blockLetPlan, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func cloneIntMap(src map[string]int) map[string]int {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]int, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

type lexicalLetSnapshot struct {
	mountLets      map[string]string
	watchLetsScope map[string]string
	letTypes       map[string]string
}

func (sb *subBlockBuilder) snapshotLexicalLetScope() lexicalLetSnapshot {
	return lexicalLetSnapshot{
		mountLets:      cloneStringMap(sb.mountLets),
		watchLetsScope: cloneStringMap(sb.watchLetsScope),
		letTypes:       cloneStringMap(sb.letTypes),
	}
}

func (sb *subBlockBuilder) restoreLexicalLetScope(snap lexicalLetSnapshot) {
	sb.mountLets = snap.mountLets
	sb.watchLetsScope = snap.watchLetsScope
	sb.letTypes = snap.letTypes
}

func collectAllLetDeclLines(nodes []Node, out map[string]int) {
	for _, n := range nodes {
		switch tn := n.(type) {
		case *LetNode:
			if _, exists := out[tn.Name]; !exists {
				out[tn.Name] = tn.Pos.Line
			}
		case *ElementNode:
			for _, ns := range tn.NamedSlots {
				collectAllLetDeclLines(ns.Content, out)
			}
			collectAllLetDeclLines(tn.Children, out)
		case *IfNode:
			for _, br := range tn.Branches {
				collectAllLetDeclLines(br.Body, out)
			}
			collectAllLetDeclLines(tn.ElseBody, out)
		case *SwitchNode:
			for _, cs := range tn.Cases {
				collectAllLetDeclLines(cs.Body, out)
			}
			collectAllLetDeclLines(tn.DefaultBody, out)
		case *KeyNode:
			collectAllLetDeclLines(tn.Body, out)
		case *ForNode:
			collectAllLetDeclLines(tn.EmptyBody, out)
			collectAllLetDeclLines(tn.Body, out)
		}
	}
}

type viewExprOccurrence struct {
	expr         string
	line         int
	inWatch      bool
	scope        map[string]*blockLetPlan
	innerPending map[string]int
	openPending  map[string]int
	shadow       map[string]bool
}

// planViewLets validates all @let declarations belonging to sb's View with strict lexical
// block scoping (every element <Tag>...</Tag>, <:Slot>, and control-flow block scopes its
// own @let bindings and resets them on block exit), infers or qualifies types, assigns
// collision-free WatchBlock Go local variable names, and classifies each @let into
// Tier 1 (zero-alloc stack local), Tier 2 (lazy Computed[T]), or Tier 3 (LiveProp).
func (sb *subBlockBuilder) planViewLets(nodes []Node) error {
	allLetLines := make(map[string]int)
	collectAllLetDeclLines(nodes, allLetLines)
	if len(allLetLines) == 0 {
		return nil
	}

	var plans []*blockLetPlan
	var exprs []viewExprOccurrence

	recordExpr := func(
		e string,
		line int,
		inWatch bool,
		scope map[string]*blockLetPlan,
		innerPending map[string]int,
		openPending map[string]int,
		shadow map[string]bool,
	) {
		if strings.TrimSpace(e) == "" {
			return
		}
		exprs = append(exprs, viewExprOccurrence{
			expr:         e,
			line:         line,
			inWatch:      inWatch,
			scope:        clonePlanMap(scope),
			innerPending: cloneIntMap(innerPending),
			openPending:  cloneIntMap(openPending),
			shadow:       cloneBoolMap(shadow),
		})
	}

	loopVars := make(map[string]bool, len(sb.loops)+1)
	for _, lp := range sb.loops {
		loopVars[lp.itemVar] = true
	}
	if sb.scopedSlotVar != "" {
		loopVars[sb.scopedSlotVar] = true
	}
	selfSig := sb.gc.peers[sb.gc.comp.Name]

	// collectChildViewExprs scans expressions inside a nested child View (outside sb's own
	// WatchBlock -> inWatch = false), preserving the exact lexical @let scope active at
	// the point where the child View was entered and tracking inner shadowing.
	var collectChildViewExprs func(
		childNodes []Node,
		scope map[string]*blockLetPlan,
		openPending map[string]int,
		inheritedShadow map[string]bool,
	)
	collectChildViewExprs = func(
		childNodes []Node,
		scope map[string]*blockLetPlan,
		openPending map[string]int,
		inheritedShadow map[string]bool,
	) {
		curShadow := cloneBoolMap(inheritedShadow)
		for _, cn := range childNodes {
			switch tn := cn.(type) {
			case *LetNode:
				recordExpr(tn.Expr, tn.Pos.Line, false, scope, nil, openPending, curShadow)
				if curShadow == nil {
					curShadow = make(map[string]bool)
				}
				curShadow[tn.Name] = true
			case *ElementNode:
				for _, a := range tn.Attrs {
					if isGoExprAttr(a) {
						recordExpr(a.Value, a.Pos.Line, false, scope, nil, openPending, curShadow)
					}
				}
				for _, ns := range tn.NamedSlots {
					nsShadow := cloneBoolMap(curShadow)
					if ns.LetVar != "" {
						if nsShadow == nil {
							nsShadow = make(map[string]bool)
						}
						nsShadow[ns.LetVar] = true
					}
					collectChildViewExprs(ns.Content, scope, openPending, nsShadow)
				}
				childShadow := curShadow
				if tn.Tag == "PortalTemplate" {
					if lv := extractPortalTemplateLetVar(tn); lv != "" {
						childShadow = cloneBoolMap(curShadow)
						if childShadow == nil {
							childShadow = make(map[string]bool)
						}
						childShadow[lv] = true
					}
				}
				collectChildViewExprs(tn.Children, scope, openPending, childShadow)
			case *IfNode:
				for _, br := range tn.Branches {
					recordExpr(br.Cond, br.Pos.Line, false, scope, nil, openPending, curShadow)
					collectChildViewExprs(br.Body, scope, openPending, curShadow)
				}
				collectChildViewExprs(tn.ElseBody, scope, openPending, curShadow)
			case *SwitchNode:
				recordExpr(tn.Expr, tn.Pos.Line, false, scope, nil, openPending, curShadow)
				for _, cs := range tn.Cases {
					recordExpr(cs.Expr, cs.Pos.Line, false, scope, nil, openPending, curShadow)
					collectChildViewExprs(cs.Body, scope, openPending, curShadow)
				}
				collectChildViewExprs(tn.DefaultBody, scope, openPending, curShadow)
			case *KeyNode:
				recordExpr(tn.KeyExpr, tn.Pos.Line, false, scope, nil, openPending, curShadow)
				collectChildViewExprs(tn.Body, scope, openPending, curShadow)
			case *ForNode:
				recordExpr(tn.ItemsExpr, tn.Pos.Line, false, scope, nil, openPending, curShadow)
				collectChildViewExprs(tn.EmptyBody, scope, openPending, curShadow)
				forShadow := cloneBoolMap(curShadow)
				if forShadow == nil {
					forShadow = make(map[string]bool)
				}
				forShadow[tn.ItemVar] = true
				recordExpr(tn.TrackExpr, tn.Pos.Line, false, scope, nil, openPending, forShadow)
				collectChildViewExprs(tn.Body, scope, openPending, forShadow)
			}
		}
	}

	var walkLexicalBlock func(
		list []Node,
		outerScope map[string]*blockLetPlan,
		outerTypes map[string]string,
		outerPending map[string]int,
		depth int,
	) error

	walkLexicalBlock = func(
		list []Node,
		outerScope map[string]*blockLetPlan,
		outerTypes map[string]string,
		outerPending map[string]int,
		depth int,
	) error {
		curScope := clonePlanMap(outerScope)
		if curScope == nil {
			curScope = make(map[string]*blockLetPlan)
		}
		curTypes := cloneStringMap(outerTypes)
		if curTypes == nil {
			curTypes = make(map[string]string)
		}
		declaredHere := make(map[string]*blockLetPlan)
		innerPending := make(map[string]int)
		for _, n := range list {
			if ln, ok := n.(*LetNode); ok {
				if _, exists := innerPending[ln.Name]; !exists {
					innerPending[ln.Name] = ln.Pos.Line
				}
			}
		}
		mergedOpenPending := func() map[string]int {
			if len(outerPending) == 0 && len(innerPending) == 0 {
				return nil
			}
			m := make(map[string]int, len(outerPending)+len(innerPending))
			for k, v := range outerPending {
				m[k] = v
			}
			for k, v := range innerPending {
				m[k] = v
			}
			return m
		}

		for _, n := range list {
			switch tn := n.(type) {
			case *LetNode:
				if tn.Name == sb.gc.comp.Receiver {
					return fmt.Errorf("%s:%d: @let variable %q conflicts with component receiver",
						sb.gc.file.Filename, tn.Pos.Line, tn.Name)
				}
				if loopVars[tn.Name] {
					return fmt.Errorf("%s:%d: @let variable %q conflicts with enclosing loop or slot variable",
						sb.gc.file.Filename, tn.Pos.Line, tn.Name)
				}
				if prev, dup := declaredHere[tn.Name]; dup {
					return fmt.Errorf("%s:%d: duplicate @let declaration %q in the same block (previously declared at line %d)",
						sb.gc.file.Filename, tn.Pos.Line, tn.Name, prev.node.Pos.Line)
				}

				// In `@let x = expr`, RHS `expr` may read an OUTER block's `x` (`@let x = x + 1`),
				// while referencing `x` with no outer `x` fails use-before-declaration via openPending!
				opBefore := mergedOpenPending()
				rhsInnerPending := cloneIntMap(innerPending)
				if curScope[tn.Name] != nil {
					delete(rhsInnerPending, tn.Name)
				}
				recordExpr(tn.Expr, tn.Pos.Line, true, curScope, rhsInnerPending, opBefore, nil)
				delete(innerPending, tn.Name)

				plan := &blockLetPlan{
					node:  tn,
					depth: depth,
				}
				for _, sp := range scanGoVarIdents(tn.Expr) {
					if dep := curScope[sp.name]; dep != nil {
						plan.deps = append(plan.deps, dep)
					}
				}
				if tn.TypeExpr != "" {
					qualType := tn.TypeExpr
					if resolved, ok := sb.gc.resolvePeerPropType(tn.TypeExpr, selfSig, sb.gc.comp.TypeArgs); ok {
						qualType = resolved
					}
					plan.explicitType = qualType
					plan.inferredType = qualType
					plan.hasType = true
					curTypes[tn.Name] = qualType
				} else if typ, ok := sb.gc.inferLetExprType(tn.Expr, curTypes); ok {
					plan.inferredType = typ
					plan.hasType = true
					curTypes[tn.Name] = typ
				} else {
					delete(curTypes, tn.Name)
				}

				declaredHere[tn.Name] = plan
				curScope[tn.Name] = plan
				plans = append(plans, plan)

			case *ElementNode:
				op := mergedOpenPending()
				if tn.Tag == "slot" {
					for _, a := range tn.Attrs {
						if a.Name != "name" && isGoExprAttr(a) {
							recordExpr(a.Value, a.Pos.Line, false, curScope, innerPending, op, nil)
						}
					}
					collectChildViewExprs(tn.Children, curScope, op, nil)
					continue
				}
				if tn.Tag == "Portal" || tn.Tag == "PortalTemplate" || tn.Tag == "PortalOutlet" {
					for _, a := range tn.Attrs {
						if isGoExprAttr(a) {
							recordExpr(a.Value, a.Pos.Line, false, curScope, innerPending, op, nil)
						}
					}
					var sh map[string]bool
					if tn.Tag == "PortalTemplate" {
						if lv := extractPortalTemplateLetVar(tn); lv != "" {
							sh = map[string]bool{lv: true}
						}
					}
					collectChildViewExprs(tn.Children, curScope, op, sh)
					continue
				}
				_, isNative := sb.gc.cat.LookupWidget(tn.Tag)
				if !isNative {
					for _, a := range tn.Attrs {
						if isGoExprAttr(a) {
							recordExpr(a.Value, a.Pos.Line, false, curScope, innerPending, op, nil)
						}
					}
					for _, ns := range tn.NamedSlots {
						var sh map[string]bool
						if ns.LetVar != "" {
							sh = map[string]bool{ns.LetVar: true}
						}
						collectChildViewExprs(ns.Content, curScope, op, sh)
					}
					collectChildViewExprs(tn.Children, curScope, op, nil)
					continue
				}

				// Native widget in this View:
				isContainer := len(tn.Children) > 0 || len(tn.NamedSlots) > 0
				hasContainerHidden := false
				for _, a := range tn.Attrs {
					if a.Name == "hidden" && isContainer {
						hasContainerHidden = true
					}
					if !isGoExprAttr(a) {
						continue
					}
					inWatch := isNativeWatchOnlyAttr(a, isContainer)
					recordExpr(a.Value, a.Pos.Line, inWatch, curScope, innerPending, op, nil)
				}
				for _, ns := range tn.NamedSlots {
					if err := walkLexicalBlock(ns.Content, curScope, curTypes, op, depth+1); err != nil {
						return err
					}
				}
				if hasContainerHidden {
					collectChildViewExprs(tn.Children, curScope, op, nil)
				} else if len(tn.Children) > 0 {
					if err := walkLexicalBlock(tn.Children, curScope, curTypes, op, depth+1); err != nil {
						return err
					}
				}

			case *IfNode:
				op := mergedOpenPending()
				for _, br := range tn.Branches {
					recordExpr(br.Cond, br.Pos.Line, false, curScope, innerPending, op, nil)
					collectChildViewExprs(br.Body, curScope, op, nil)
				}
				collectChildViewExprs(tn.ElseBody, curScope, op, nil)

			case *SwitchNode:
				op := mergedOpenPending()
				recordExpr(tn.Expr, tn.Pos.Line, false, curScope, innerPending, op, nil)
				for _, cs := range tn.Cases {
					recordExpr(cs.Expr, cs.Pos.Line, false, curScope, innerPending, op, nil)
					collectChildViewExprs(cs.Body, curScope, op, nil)
				}
				collectChildViewExprs(tn.DefaultBody, curScope, op, nil)

			case *KeyNode:
				op := mergedOpenPending()
				recordExpr(tn.KeyExpr, tn.Pos.Line, false, curScope, innerPending, op, nil)
				collectChildViewExprs(tn.Body, curScope, op, nil)

			case *ForNode:
				op := mergedOpenPending()
				recordExpr(tn.ItemsExpr, tn.Pos.Line, false, curScope, innerPending, op, nil)
				collectChildViewExprs(tn.EmptyBody, curScope, op, nil)
				sh := map[string]bool{tn.ItemVar: true}
				recordExpr(tn.TrackExpr, tn.Pos.Line, false, curScope, innerPending, op, sh)
				collectChildViewExprs(tn.Body, curScope, op, sh)
			}
		}
		return nil
	}

	if err := walkLexicalBlock(nodes, nil, sb.letTypes, nil, 0); err != nil {
		return err
	}

	// Validate Temporal Dead Zone (use-before-declaration), out-of-scope block exit access,
	// and classify cross-closure capture vs WatchBlock usage.
	for _, occ := range exprs {
		for _, sp := range scanGoVarIdents(occ.expr) {
			if occ.shadow[sp.name] || sp.name == sb.gc.comp.Receiver || loopVars[sp.name] {
				continue
			}
			// Same-block forward reference (Temporal Dead Zone) always errors, even if an outer block also had `sp.name`.
			if declLine, pendingHere := occ.innerPending[sp.name]; pendingHere {
				return fmt.Errorf("%s:%d: cannot reference @let variable %q before its declaration (declared at line %d)",
					sb.gc.file.Filename, occ.line, sp.name, declLine)
			}
			if plan, inScope := occ.scope[sp.name]; inScope && plan != nil {
				if occ.inWatch {
					plan.usedInWatch = true
				} else {
					plan.captured = true
				}
				continue
			}
			if declLine, pendingOuter := occ.openPending[sp.name]; pendingOuter {
				return fmt.Errorf("%s:%d: cannot reference @let variable %q before its declaration (declared at line %d)",
					sb.gc.file.Filename, occ.line, sp.name, declLine)
			}
			// Inherited @let from an enclosing View (`@if`/`@for`/etc.) or known package-level Go symbol:
			if _, inherited := sb.mountLets[sp.name]; inherited {
				continue
			}
			if _, isImpAlias := selfSig.TypeImports[sp.name]; isImpAlias {
				continue
			}
			if selfSig.KnownPkgSymbols[sp.name] || isGoPredeclaredValueIdent(sp.name) {
				continue
			}
			if declLine, wasInnerLet := allLetLines[sp.name]; wasInnerLet {
				return fmt.Errorf("%s:%d: @let variable %q is out of scope outside its declaring block (declared at line %d)",
					sb.gc.file.Filename, occ.line, sp.name, declLine)
			}
		}
	}

	// Backward transitive promotion along exact lexical dependency edges: if plan[i] is
	// captured (evaluated in mountBody), every lexical @let dependency it reads must also be promoted.
	for i := len(plans) - 1; i >= 0; i-- {
		if !plans[i].captured {
			continue
		}
		for _, dep := range plans[i].deps {
			dep.captured = true
		}
	}

	nameCounts := make(map[string]int, len(plans))
	for _, plan := range plans {
		nameCounts[plan.node.Name]++
	}
	sb.letPlans = make(map[*LetNode]*blockLetPlan, len(plans))
	for idx, plan := range plans {
		if plan.depth == 0 && nameCounts[plan.node.Name] == 1 {
			plan.goWatchVar = plan.node.Name
		} else {
			plan.goWatchVar = fmt.Sprintf("_lv%d_%s", idx+1, plan.node.Name)
		}
		sb.letPlans[plan.node] = plan
	}
	return nil
}

func isGoPredeclaredValueIdent(name string) bool {
	switch name {
	case "true", "false", "nil", "iota",
		"append", "cap", "clear", "close", "complex", "copy", "delete", "imag",
		"len", "make", "max", "min", "new", "panic", "print", "println", "real", "recover":
		return true
	default:
		return isGoPredeclaredOrTypeKeyword(name)
	}
}

func isGoExprAttr(a AttrDecl) bool {
	switch a.Kind {
	case AttrExpr, AttrModel, AttrClassCond, AttrEvent, AttrRef, AttrRawProp:
		return true
	case AttrTransition:
		return a.Name == ""
	default:
		return false
	}
}

func isNativeWatchOnlyAttr(a AttrDecl, isContainer bool) bool {
	if a.Kind == AttrClassCond {
		return true
	}
	if a.Kind != AttrExpr {
		return false
	}
	switch a.Name {
	case "expand", "flex", "clip", "class", "testID":
		return false
	case "hidden":
		return !isContainer
	default:
		return true
	}
}

func (sb *subBlockBuilder) bindLexicalType(name string, plan *blockLetPlan) {
	if plan != nil && plan.hasType {
		if sb.letTypes == nil {
			sb.letTypes = make(map[string]string)
		}
		sb.letTypes[name] = plan.inferredType
	} else if sb.letTypes != nil {
		delete(sb.letTypes, name)
	}
}

func (sb *subBlockBuilder) bindWatchScopeVar(name, goVar string) {
	if sb.watchLetsScope == nil {
		sb.watchLetsScope = make(map[string]string)
	}
	sb.watchLetsScope[name] = goVar
}

func (sb *subBlockBuilder) emitLet(n *LetNode) error {
	plan := sb.letPlans[n]
	if plan == nil || !plan.captured {
		// Tier 1: Zero-allocation stack local inside WatchBlock!
		// Evaluate RHS against current watchLetsScope BEFORE updating n.Name (supports `@let x = x + 1`).
		rewrittenWatchExpr := sb.rewriteWatchExpr(n.Expr)
		goVar := n.Name
		var explicitType string
		if plan != nil {
			goVar = plan.goWatchVar
			explicitType = plan.explicitType
		}
		delete(sb.mountLets, n.Name)
		sb.bindWatchScopeVar(n.Name, goVar)
		sb.bindLexicalType(n.Name, plan)
		sb.watchLets = append(sb.watchLets, watchLetDecl{
			kind:     watchLetStackLocal,
			goVar:    goVar,
			typeExpr: explicitType,
			expr:     rewrittenWatchExpr,
			line:     n.Pos.Line,
		})
		return nil
	}

	sb.gc.letCounter++
	letVar := fmt.Sprintf("_let%d", sb.gc.letCounter)
	mountExpr := sb.rewriteMountExpr(n.Expr)
	rewrittenWatchExpr := sb.rewriteWatchExpr(n.Expr)
	getterExpr := fmt.Sprintf("(%s.Get())", letVar)

	if plan.hasType {
		// Tier 2: Lazy, memoized signals.Computed[T] (0 evals when hidden, 1 eval across all consumers).
		pLine := preambleLine(sb.gc.emitInlineLoopCaptures(sb.loops))
		fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := m.Runtime().NewComputed(func() %s {\n%s//line %s:%d\n\t\treturn %s\n\t})\n",
			sb.gc.file.Filename, n.Pos.Line, letVar, plan.inferredType, pLine, sb.gc.file.Filename, n.Pos.Line, mountExpr)
		if sb.mountLets == nil {
			sb.mountLets = make(map[string]string)
		}
		sb.mountLets[n.Name] = getterExpr
		sb.bindLexicalType(n.Name, plan)
		if plan.usedInWatch {
			sb.bindWatchScopeVar(n.Name, plan.goWatchVar)
			sb.watchLets = append(sb.watchLets, watchLetDecl{
				kind:   watchLetFromComputed,
				goVar:  plan.goWatchVar,
				sigVar: letVar,
				line:   n.Pos.Line,
			})
		} else {
			sb.bindWatchScopeVar(n.Name, getterExpr)
		}
		return nil
	}

	// Tier 3 fallback: type-inferred NewLiveProp synced by WatchBlock.
	rt := sb.gc.rtPkg
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := %s.NewLiveProp(m, %s)\n",
		sb.gc.file.Filename, n.Pos.Line, letVar, rt, mountExpr)
	if sb.mountLets == nil {
		sb.mountLets = make(map[string]string)
	}
	sb.mountLets[n.Name] = getterExpr
	sb.bindWatchScopeVar(n.Name, plan.goWatchVar)
	sb.bindLexicalType(n.Name, plan)
	sb.watchLets = append(sb.watchLets, watchLetDecl{
		kind:     watchLetLiveSync,
		goVar:    plan.goWatchVar,
		typeExpr: plan.explicitType,
		expr:     rewrittenWatchExpr,
		sigVar:   letVar,
		line:     n.Pos.Line,
	})
	return nil
}

func (sb *subBlockBuilder) rewriteMountExpr(expr string) string {
	rewritten := rewriteLetIdents(expr, sb.mountLets)
	return rewriteDollarVars(rewritten, sb.loops)
}

func (sb *subBlockBuilder) rewriteWatchExpr(expr string) string {
	rewritten := rewriteLetIdents(expr, sb.watchLetsScope)
	return rewriteDollarVars(rewritten, sb.loops)
}

func hasActiveWatchLets(wlets []watchLetDecl) bool {
	for _, wl := range wlets {
		if wl.kind == watchLetStackLocal || wl.kind == watchLetLiveSync {
			return true
		}
	}
	return false
}

type inheritedLetScope struct {
	repls         map[string]string
	types         map[string]string
	scopedSlotVar string
}

func extractPortalTemplateLetVar(el *ElementNode) string {
	for _, a := range el.Attrs {
		if strings.HasPrefix(a.Name, "let:") {
			return strings.TrimPrefix(a.Name, "let:")
		}
	}
	return ""
}

func (sb *subBlockBuilder) childLetScope(shadowVar string, shadowType ...string) inheritedLetScope {
	repls := cloneStringMap(sb.mountLets)
	types := cloneStringMap(sb.letTypes)
	if shadowVar != "" {
		delete(repls, shadowVar)
		if len(shadowType) > 0 && shadowType[0] != "" {
			if types == nil {
				types = make(map[string]string)
			}
			types[shadowVar] = shadowType[0]
		} else {
			delete(types, shadowVar)
		}
	}
	return inheritedLetScope{
		repls:         repls,
		types:         types,
		scopedSlotVar: shadowVar,
	}
}

type inferredLetType struct {
	typ     string
	untyped bool
	ok      bool
}

func promoteUntypedNumericKind(a, b string) (string, bool) {
	if a == "string" && b == "string" {
		return "string", true
	}
	rank := func(t string) int {
		switch t {
		case "int":
			return 1
		case "rune":
			return 2
		case "float64":
			return 3
		default:
			return 0
		}
	}
	ra, rb := rank(a), rank(b)
	if ra == 0 || rb == 0 {
		return "", false
	}
	if ra >= rb {
		return a, true
	}
	return b, true
}

// inferLetExprType performs stdlib go/parser AST type inference on expr (strictly
// distinguishing Go untyped constants like `2` or `0.5` from concrete types like
// `float32` or `time.Duration`) so cross-closure @let declarations lower to lazy
// Computed[T] whenever exact, and safely fall back to NewLiveProp when unknown.
func (gc *genCtx) inferLetExprType(rawExpr string, localTypes map[string]string) (string, bool) {
	sanitized := transformDollarTokens(rawExpr, func(ident string) (string, bool) {
		switch ident {
		case "index", "count":
			return "int(0)", true
		case "first", "last", "even", "odd":
			return "bool(true)", true
		default:
			return "", false
		}
	})
	parsed, err := goparser.ParseExpr(sanitized)
	if err != nil {
		return "", false
	}
	selfSig := gc.peers[gc.comp.Name]
	fset := token.NewFileSet()

	qualifyConcrete := func(rawType string) inferredLetType {
		if q, ok := gc.resolvePeerPropType(rawType, selfSig, gc.comp.TypeArgs); ok {
			return inferredLetType{typ: q, untyped: false, ok: true}
		}
		return inferredLetType{}
	}

	var infer func(e ast.Expr) inferredLetType
	infer = func(e ast.Expr) inferredLetType {
		switch n := e.(type) {
		case *ast.ParenExpr:
			return infer(n.X)
		case *ast.BasicLit:
			switch n.Kind {
			case token.STRING:
				return inferredLetType{typ: "string", untyped: true, ok: true}
			case token.INT:
				return inferredLetType{typ: "int", untyped: true, ok: true}
			case token.FLOAT:
				return inferredLetType{typ: "float64", untyped: true, ok: true}
			case token.CHAR:
				return inferredLetType{typ: "rune", untyped: true, ok: true}
			}
		case *ast.Ident:
			switch n.Name {
			case "true", "false":
				return inferredLetType{typ: "bool", untyped: true, ok: true}
			}
			if t, ok := localTypes[n.Name]; ok && t != "" {
				return inferredLetType{typ: t, untyped: false, ok: true}
			}
		case *ast.UnaryExpr:
			switch n.Op {
			case token.NOT:
				inner := infer(n.X)
				if inner.ok && !inner.untyped {
					return inner
				}
				return inferredLetType{typ: "bool", untyped: inner.ok && inner.untyped, ok: true}
			case token.ADD, token.SUB, token.XOR:
				return infer(n.X)
			case token.AND:
				if tx := infer(n.X); tx.ok && !tx.untyped {
					return inferredLetType{typ: "*" + tx.typ, untyped: false, ok: true}
				}
			}
		case *ast.StarExpr:
			if tx := infer(n.X); tx.ok && strings.HasPrefix(tx.typ, "*") {
				return inferredLetType{typ: strings.TrimPrefix(tx.typ, "*"), untyped: false, ok: true}
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ, token.LAND, token.LOR:
				return inferredLetType{typ: "bool", untyped: false, ok: true}
			case token.SHL, token.SHR:
				// Go spec: shift result type depends ONLY on left operand X (never shift count Y).
				lx := infer(n.X)
				if !lx.ok {
					return inferredLetType{}
				}
				if !lx.untyped {
					return lx
				}
				ry := infer(n.Y)
				if ry.ok && ry.untyped {
					return inferredLetType{typ: "int", untyped: true, ok: true}
				}
				// Non-constant shift of untyped constant (`1 << shift`) defaults to `int` in standalone assignment.
				return inferredLetType{typ: "int", untyped: false, ok: true}
			default:
				lx := infer(n.X)
				ry := infer(n.Y)
				// Never guess when either side is unknown (e.g. `2 * time.Second` or `2 * extPkg.Fn()`):
				// returning ok=false falls back to NewLiveProp so Go's compiler infers the exact type.
				if !lx.ok || !ry.ok {
					return inferredLetType{}
				}
				if !lx.untyped && !ry.untyped {
					if lx.typ == ry.typ {
						return lx
					}
					return inferredLetType{}
				}
				if !lx.untyped {
					return lx
				}
				if !ry.untyped {
					return ry
				}
				if promoted, ok := promoteUntypedNumericKind(lx.typ, ry.typ); ok {
					return inferredLetType{typ: promoted, untyped: true, ok: true}
				}
				return inferredLetType{}
			}
		case *ast.CompositeLit:
			if n.Type != nil {
				return qualifyConcrete(formatGoTypeAST(fset, n.Type))
			}
		case *ast.IndexExpr:
			if tx := infer(n.X); tx.ok && strings.HasPrefix(tx.typ, "[]") {
				return inferredLetType{typ: strings.TrimPrefix(tx.typ, "[]"), untyped: false, ok: true}
			}
		case *ast.CallExpr:
			switch fn := n.Fun.(type) {
			case *ast.Ident:
				switch fn.Name {
				case "len", "cap":
					return inferredLetType{typ: "int", untyped: false, ok: true}
				case "bool", "byte", "float32", "float64", "int", "int8", "int16", "int32", "int64",
					"rune", "string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
					return inferredLetType{typ: fn.Name, untyped: false, ok: true}
				}
				if ret, ok := selfSig.PkgFuncReturns[fn.Name]; ok {
					return qualifyConcrete(ret)
				}
			case *ast.SelectorExpr:
				if pkgIdent, ok := fn.X.(*ast.Ident); ok {
					switch pkgIdent.Name + "." + fn.Sel.Name {
					case "fmt.Sprintf", "fmt.Sprint", "fmt.Sprintln",
						"strings.TrimSpace", "strings.ToLower", "strings.ToUpper", "strings.Join",
						"strconv.Itoa":
						return inferredLetType{typ: "string", untyped: false, ok: true}
					}
					if pkgIdent.Name == gc.comp.Receiver {
						if ret, ok := selfSig.MethodReturns[fn.Sel.Name]; ok {
							return qualifyConcrete(ret)
						}
					}
				}
				if fn.Sel.Name == "Get" && len(n.Args) == 0 {
					if innerSel, ok := fn.X.(*ast.SelectorExpr); ok {
						if recvIdent, ok := innerSel.X.(*ast.Ident); ok && recvIdent.Name == gc.comp.Receiver {
							fieldName := innerSel.Sel.Name
							for _, p := range gc.comp.Params {
								if p.Name == fieldName && (p.Kind == ParamIn || p.Kind == ParamModel) {
									return qualifyConcrete(p.TypeExpr)
								}
							}
							if rawFieldType, ok := selfSig.FieldTypes[fieldName]; ok {
								if elemType, ok := unwrapGenericTypeArg(rawFieldType); ok {
									return qualifyConcrete(elemType)
								}
							}
						}
					}
				}
			}
		}
		return inferredLetType{}
	}
	res := infer(parsed)
	if !res.ok {
		return "", false
	}
	return res.typ, true
}

func unwrapGenericTypeArg(rawType string) (string, bool) {
	openIdx := strings.IndexByte(rawType, '[')
	closeIdx := strings.LastIndexByte(rawType, ']')
	if openIdx < 0 || closeIdx <= openIdx+1 {
		return "", false
	}
	return strings.TrimSpace(rawType[openIdx+1 : closeIdx]), true
}
