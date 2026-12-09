package richtext

import (
	"strings"
	"testing"

	"github.com/gradii/gx/style"
)

func TestMultiNodeTypedASTSanitizeAndEquality(t *testing.T) {
	// 1. Malicious user input: [size=9999], disallowed javascript: link, unclosed [b], 30 newlines.
	malicious := "[size=9999]HUGE[/size] [link=javascript:alert(1)]click[/link] [link=mention:alice]@alice[/link] [b]unclosed" + strings.Repeat("\n", 30) + "end"
	doc := ParseSafeMarkup(malicious, PolicySafeUserMarkup())

	// Type-switch directly on concrete AST structs (go/ast ergonomics!).
	if len(doc.Nodes) == 0 {
		t.Fatal("expected parsed nodes")
	}
	fsNode, ok := doc.Nodes[0].(FontSizeNode)
	if !ok || fsNode.SizePx != 18 {
		t.Fatalf("expected FontSizeNode clamped to 18px, got %T %+v", doc.Nodes[0], doc.Nodes[0])
	}

	foundMention := false
	nlCount := 0
	for _, n := range doc.Nodes {
		switch typed := n.(type) {
		case LinkNode:
			if typed.Scheme == "javascript" {
				t.Fatalf("disallowed javascript LinkNode survived: %+v", typed)
			}
			if typed.Scheme == "mention" && typed.Payload == "alice" {
				foundMention = true
			}
		case BreakNode:
			nlCount++
		}
	}
	if !foundMention {
		t.Fatalf("expected mention:alice LinkNode to survive, nodes=%+v", doc.Nodes)
	}
	if nlCount > 12 {
		t.Fatalf("expected BreakNodes capped at <= 12, got %d", nlCount)
	}

	// 2. Verify structured block AST nodes (TableNode, ListNode, HeadingNode, ImageNode, IconNode).
	trusted := New(
		Heading(2, Text("Stats")),
		BulletList(
			ListItem(BoldText("HP:"), Text(" 100")),
			ListItem(Icon("heart", 16, style.Hex(0xFF0000))),
		),
		Table(2,
			Cell(BoldText("Resource")), AlignedCell(style.AlignEnd, BoldText("Mass")),
			Cell(Text("Oxygen")), AlignedCell(style.AlignEnd, Colored(style.Hex(0x22C55E), Text("42.5 kg"))),
		),
	)
	sanTrusted := Sanitize(trusted, PolicyTrustedUI())
	if !Equal(trusted, sanTrusted) {
		t.Fatal("expected trusted structured AST to pass PolicyTrustedUI unchanged")
	}
	if plain := PlainText(trusted); !strings.Contains(plain, "Oxygen\t42.5 kg") {
		t.Fatalf("unexpected table plain text: %q", plain)
	}
}
