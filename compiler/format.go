package compiler

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Format parses a .gx source file and pretty-prints it into canonical, strictly
// idempotent .gx formatting (normalizing imports, component declarations, <style>
// rules, control-flow blocks, <Portal>, and nested element indentation).
func Format(filename string, src []byte) ([]byte, error) {
	ast, err := Parse(filename, string(src))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n", ast.Package)

	if len(ast.Imports) == 1 && ast.Imports[0].Alias == "" {
		fmt.Fprintf(&b, "\nimport %q\n", ast.Imports[0].Path)
	} else if len(ast.Imports) > 0 {
		b.WriteString("\nimport (\n")
		for _, imp := range ast.Imports {
			if imp.Alias != "" {
				fmt.Fprintf(&b, "\t%s %q\n", imp.Alias, imp.Path)
			} else {
				fmt.Fprintf(&b, "\t%q\n", imp.Path)
			}
		}
		b.WriteString(")\n")
	}

	for _, comp := range ast.Components {
		b.WriteByte('\n')
		formatComponent(&b, comp)
	}
	return b.Bytes(), nil
}

func formatComponent(b *bytes.Buffer, c ComponentDecl) {
	for _, comment := range c.Comments {
		b.WriteString(comment)
		b.WriteByte('\n')
	}
	fmt.Fprintf(b, "component (%s *%s%s) %s%s(", c.Receiver, c.Name, c.TypeArgs, c.Name, c.TypeParams)
	if len(c.Params) == 0 {
		b.WriteByte(')')
	} else {
		b.WriteByte('\n')
		for _, p := range c.Params {
			b.WriteByte('\t')
			formatParam(b, p)
			b.WriteString(",\n")
		}
		b.WriteByte(')')
	}
	if c.HasState {
		b.WriteString(" state")
	}
	b.WriteString(" {\n")

	if len(c.Styles) > 0 {
		b.WriteString("\t<style>\n")
		for _, sr := range c.Styles {
			formatStyleRule(b, sr, "\t\t")
		}
		b.WriteString("\t</style>\n")
		if len(c.Body) > 0 {
			b.WriteByte('\n')
		}
	}

	for _, n := range c.Body {
		formatNode(b, n, "\t")
	}
	b.WriteString("}\n")
}

func formatParam(b *bytes.Buffer, p ParamDecl) {
	switch p.Kind {
	case ParamIn:
		fmt.Fprintf(b, "in %s: %s", p.Name, p.TypeExpr)
		if p.DefaultExpr != "" {
			fmt.Fprintf(b, " = %s", p.DefaultExpr)
		}
	case ParamModel:
		fmt.Fprintf(b, "model %s: %s", p.Name, p.TypeExpr)
		if p.DefaultExpr != "" {
			fmt.Fprintf(b, " = %s", p.DefaultExpr)
		}
	case ParamOut:
		if p.OutArgType == "" {
			fmt.Fprintf(b, "out %s()", p.Name)
		} else if p.OutArgName != "" {
			fmt.Fprintf(b, "out %s(%s %s)", p.Name, p.OutArgName, p.OutArgType)
		} else {
			fmt.Fprintf(b, "out %s(%s)", p.Name, p.OutArgType)
		}
	case ParamSlot:
		if p.SlotArgType == "" {
			fmt.Fprintf(b, "slot %s", p.Name)
		} else if p.SlotArgName != "" {
			fmt.Fprintf(b, "slot %s(%s: %s)", p.Name, p.SlotArgName, p.SlotArgType)
		} else {
			fmt.Fprintf(b, "slot %s(%s)", p.Name, p.SlotArgType)
		}
	}
}

func formatStyleRule(b *bytes.Buffer, sr StyleRuleDecl, indent string) {
	if len(sr.Pseudos) == 0 && len(sr.Props) == 0 {
		fmt.Fprintf(b, "%s.%s {}\n", indent, sr.ClassName)
		return
	}
	if len(sr.Pseudos) == 0 && len(sr.Props) <= 4 {
		parts := make([]string, 0, len(sr.Props))
		for _, p := range sr.Props {
			parts = append(parts, fmt.Sprintf("%s: %s;", p.Key, p.Value))
		}
		fmt.Fprintf(b, "%s.%s { %s }\n", indent, sr.ClassName, strings.Join(parts, " "))
		return
	}
	fmt.Fprintf(b, "%s.%s {\n", indent, sr.ClassName)
	for _, p := range sr.Props {
		fmt.Fprintf(b, "%s\t%s: %s;\n", indent, p.Key, p.Value)
	}
	for _, ps := range sr.Pseudos {
		if len(ps.Props) == 0 {
			fmt.Fprintf(b, "%s\t&:%s {}\n", indent, ps.State)
			continue
		}
		spParts := make([]string, 0, len(ps.Props))
		for _, sp := range ps.Props {
			spParts = append(spParts, fmt.Sprintf("%s: %s;", sp.Key, sp.Value))
		}
		fmt.Fprintf(b, "%s\t&:%s { %s }\n", indent, ps.State, strings.Join(spParts, " "))
	}
	fmt.Fprintf(b, "%s}\n", indent)
}

func formatNode(b *bytes.Buffer, n Node, indent string) {
	switch v := n.(type) {
	case *ElementNode:
		formatElement(b, v, indent)
	case *IfNode:
		directive := "@if"
		if v.Retain {
			directive = "@show"
		}
		for i, br := range v.Branches {
			if i == 0 {
				fmt.Fprintf(b, "%s%s %s {\n", indent, directive, br.Cond)
			} else {
				fmt.Fprintf(b, " @else if %s {\n", br.Cond)
			}
			for _, ch := range br.Body {
				formatNode(b, ch, indent+"\t")
			}
			b.WriteString(indent + "}")
		}
		if len(v.ElseBody) > 0 {
			b.WriteString(" @else {\n")
			for _, ch := range v.ElseBody {
				formatNode(b, ch, indent+"\t")
			}
			b.WriteString(indent + "}")
		}
		b.WriteByte('\n')

	case *ForNode:
		fmt.Fprintf(b, "%s@for (%s of %s; track %s) {\n", indent, v.ItemVar, v.ItemsExpr, v.TrackExpr)
		for _, ch := range v.Body {
			formatNode(b, ch, indent+"\t")
		}
		b.WriteString(indent + "}")
		if len(v.EmptyBody) > 0 {
			b.WriteString(" @empty {\n")
			for _, ch := range v.EmptyBody {
				formatNode(b, ch, indent+"\t")
			}
			b.WriteString(indent + "}")
		}
		b.WriteByte('\n')

	case *SwitchNode:
		fmt.Fprintf(b, "%s@switch %s {\n", indent, v.Expr)
		for _, cs := range v.Cases {
			fmt.Fprintf(b, "%s\t@case %s {\n", indent, cs.Expr)
			for _, ch := range cs.Body {
				formatNode(b, ch, indent+"\t\t")
			}
			fmt.Fprintf(b, "%s\t}\n", indent)
		}
		if len(v.DefaultBody) > 0 {
			fmt.Fprintf(b, "%s\t@default {\n", indent)
			for _, ch := range v.DefaultBody {
				formatNode(b, ch, indent+"\t\t")
			}
			fmt.Fprintf(b, "%s\t}\n", indent)
		}
		fmt.Fprintf(b, "%s}\n", indent)

	case *KeyNode:
		fmt.Fprintf(b, "%s@key %s {\n", indent, v.KeyExpr)
		for _, ch := range v.Body {
			formatNode(b, ch, indent+"\t")
		}
		fmt.Fprintf(b, "%s}\n", indent)

	case *LetNode:
		if v.TypeExpr != "" {
			fmt.Fprintf(b, "%s@let %s %s = %s\n", indent, v.Name, v.TypeExpr, v.Expr)
		} else {
			fmt.Fprintf(b, "%s@let %s = %s\n", indent, v.Name, v.Expr)
		}
	}
}

func formatElement(b *bytes.Buffer, el *ElementNode, indent string) {
	hasChildren := len(el.Children) > 0 || len(el.NamedSlots) > 0
	multiLineAttrs := len(el.Attrs) >= 5

	fmt.Fprintf(b, "%s<%s%s", indent, el.Tag, el.TypeArgs)
	if multiLineAttrs {
		b.WriteByte('\n')
		for _, a := range el.Attrs {
			fmt.Fprintf(b, "%s\t%s\n", indent, formatAttr(a))
		}
		if !hasChildren {
			fmt.Fprintf(b, "%s/>\n", indent)
			return
		}
		fmt.Fprintf(b, "%s>\n", indent)
	} else {
		for _, a := range el.Attrs {
			b.WriteByte(' ')
			b.WriteString(formatAttr(a))
		}
		if !hasChildren {
			b.WriteString(" />\n")
			return
		}
		b.WriteString(">\n")
	}

	for _, ns := range el.NamedSlots {
		if ns.LetVar != "" {
			fmt.Fprintf(b, "%s\t<:%s let:%s>\n", indent, ns.Name, ns.LetVar)
		} else {
			fmt.Fprintf(b, "%s\t<:%s>\n", indent, ns.Name)
		}
		for _, ch := range ns.Content {
			formatNode(b, ch, indent+"\t\t")
		}
		fmt.Fprintf(b, "%s\t</:%s>\n", indent, ns.Name)
	}
	for _, ch := range el.Children {
		formatNode(b, ch, indent+"\t")
	}
	fmt.Fprintf(b, "%s</%s>\n", indent, el.Tag)
}

func formatAttr(a AttrDecl) string {
	switch a.Kind {
	case AttrTransition:
		if a.Name == "" {
			return fmt.Sprintf("@transition={%s}", a.Value)
		}
		if strings.ContainsAny(a.Value, "\n\r{}") {
			return fmt.Sprintf("@transition:%s={%s}", a.Name, a.Value)
		}
		if strings.ContainsAny(a.Value, " \t") {
			return fmt.Sprintf("@transition:%s=%s", a.Name, strconv.Quote(a.Value))
		}
		return fmt.Sprintf("@transition:%s=%s", a.Name, a.Value)
	case AttrTween:
		if strings.ContainsAny(a.Value, " \t") {
			return fmt.Sprintf("@tween:%s=%s", a.Name, strconv.Quote(a.Value))
		}
		return fmt.Sprintf("@tween:%s=%s", a.Name, a.Value)
	case AttrEvent:
		return fmt.Sprintf("@%s={%s}", a.Name, a.Value)
	case AttrModel:
		return fmt.Sprintf("model:%s={%s}", a.Name, a.Value)
	case AttrClassCond:
		return fmt.Sprintf("class:%s={%s}", a.Name, a.Value)
	case AttrRawProp:
		return fmt.Sprintf("raw:%s={%s}", a.Name, a.Value)
	case AttrRef:
		return fmt.Sprintf("ref={%s}", a.Value)
	case AttrExpr:
		return fmt.Sprintf("%s={%s}", a.Name, a.Value)
	case AttrStaticInt, AttrStaticFloat, AttrStaticBool:
		if a.Kind == AttrStaticBool && strings.HasPrefix(a.Name, "let:") && a.Value == "true" {
			return a.Name
		}
		return fmt.Sprintf("%s=%s", a.Name, a.Value)
	default:
		return fmt.Sprintf("%s=%s", a.Name, strconv.Quote(a.Value))
	}
}
