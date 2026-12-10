package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatNormalizesAllConstructsAndIsStrictlyIdempotent(t *testing.T) {
	const messyGX = `package   dashboard

import (  "fmt"
  aliasPkg   "strings" )

// Detached file comment that sits above a blank line

// SummaryPanel renders the colony summary header and actions.
component ( u * SummaryPanel[ T   any , K   comparable ] )   SummaryPanel[T   any,  K comparable](
in Title : string = "Colony" ,
   in Count int = 0,
model Query:string="",
out   Refresh( ),
out Select( id : string ) ,
slot   Header ,
slot Row( r : RowCtx[T] ),
slot
)   state   {
<style>
  .card {   padding:   12   16 ; radius: 8; bg: $surface.card; border:   1   $border.subtle; }
  .btn {
    padding: 6 12; radius: 6; font-size: 14; bg: $surface.elevated; color: $text.primary;
    &:hover { bg:   $surface.hover ;   border-color: $border.focus; }
  }
</style>
<Panel   class="card"   expand="both" >
<VBox gap=8>
  @if   u.Loading.Get()   {
    <Label text="Loading..." />
  }   @else   if u.Error.Get() != "" {
    <Label text={ u.Error.Get() } />
  } @else {
    @for (  item   of   u.Items.Get() ;   track   item.ID  ) {
      <HBox gap=4>
        <Label text={ fmt.Sprintf("%s", aliasPkg.TrimSpace(item.Name)) } />
        <CustomRow
          Alpha="true"
          Beta=42
          Gamma=3.5
          Delta=false
          raw:Policy={item.Policy}
          @Click={u.selectItem(item)}
        >
          <:Row let:ctx>
            <Label text={ctx.Label} />
          </:Row>
        </CustomRow>
      </HBox>
    }   @empty   {
      <Label text="Empty" />
    }
  }
  @switch u.Tab.Get() {
    @case "overview":
      <slot name="Header" />
    @case "details" {
      <slot />
    }
    @default:
      <Label text="Fallback" />
  }
  @key u.Version.Get() {
    <Portal layer="modal" @transition:fade=120ms>
      <Panel ref={&u.modalRef}>
        <Button class="btn" class:card={u.Count.Get() > 0} label="Close" flat @Click={u.Refresh.Emit(nil)} />
      </Panel>
    </Portal>
  }
</VBox>
</Panel>
}
`
	pass1, err := Format("dashboard.gx", []byte(messyGX))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	pass2, err := Format("dashboard.gx", pass1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v\n--- pass 1 ---\n%s", err, string(pass1))
	}
	if !bytes.Equal(pass1, pass2) {
		t.Fatalf("Format is NOT idempotent!\n--- pass 1 ---\n%s\n--- pass 2 ---\n%s", string(pass1), string(pass2))
	}

	formatted := string(pass1)
	for _, needle := range []string{
		"package dashboard\n",
		"// SummaryPanel renders the colony summary header and actions.\ncomponent (u *SummaryPanel[T, K]) SummaryPanel[T any, K comparable](\n",
		"\tin Title: string = \"Colony\",\n",
		"\tin Count: int = 0,\n",
		"\tmodel Query: string = \"\",\n",
		"\tout Refresh(),\n",
		"\tout Select(id string),\n",
		"\tslot Header,\n",
		"\tslot Row(r: RowCtx[T]),\n",
		"\tslot Children,\n",
		") state {\n",
		"\t<style>\n\t\t.card { padding: 12 16; radius: 8; bg: $surface.card; border: 1 $border.subtle; }\n",
		"\t\t\t&:hover { bg: $surface.hover; border-color: $border.focus; }\n",
		"@if u.Loading.Get() {\n",
		"} @else if u.Error.Get() != \"\" {\n",
		"} @else {\n",
		"@for (item of u.Items.Get(); track item.ID) {\n",
		"} @empty {\n",
		"@switch u.Tab.Get() {\n\t\t\t\t@case \"overview\" {\n",
		"\t\t\t\t@default {\n",
		"<Portal layer=\"modal\" @transition:fade=120ms>\n",
		`Alpha="true"`,
		"raw:Policy={item.Policy}",
		"<:Row let:ctx>",
	} {
		if !strings.Contains(formatted, needle) {
			t.Fatalf("formatted .gx output missing canonical construct %q:\n%s", needle, formatted)
		}
	}
}

func TestFormatIdempotencyAcrossRepositoryGXFiles(t *testing.T) {
	roots := []string{
		filepath.Join("..", "tkit"),
		filepath.Join("..", "godot", "examples", "gallery", "app"),
	}
	tested := 0
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".gx") {
				continue
			}
			full := filepath.Join(root, ent.Name())
			raw, err := os.ReadFile(full)
			if err != nil {
				// Concurrent worker may be splitting files; skip disappeared file safely.
				continue
			}
			p1, err := Format(ent.Name(), raw)
			if err != nil {
				t.Fatalf("Format(%s) pass 1 failed: %v", full, err)
			}
			p2, err := Format(ent.Name(), p1)
			if err != nil {
				t.Fatalf("Format(%s) pass 2 failed: %v", full, err)
			}
			if !bytes.Equal(p1, p2) {
				t.Fatalf("Format(%s) not idempotent!\n--- p1 ---\n%s\n--- p2 ---\n%s", full, string(p1), string(p2))
			}
			tested++
		}
	}
	if tested == 0 {
		t.Log("no external .gx files present during test run")
	}
}
