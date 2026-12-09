package headless

import (
	"math/rand"
	"testing"

	"github.com/gradii/gx/style"
)

func TestHeightTree16WayVariableInsertDeleteAndCollapse(t *testing.T) {
	const N = 1000
	ht := NewVariableHeightTree(N, 30)
	truth := make([]float32, N)
	for i := range truth {
		truth[i] = 30
	}

	rng := rand.New(rand.NewSource(42))
	// Measure random chat message heights between 20px and 140px.
	for step := 0; step < 300; step++ {
		idx := rng.Intn(len(truth))
		h := float32(20 + rng.Intn(121))
		truth[idx] = h
		ht.SetRowHeight(idx, h)
	}

	// Insert 25 new rows in the middle (triggers 16-way leaf & internal splits).
	ht.InsertRange(123, 25)
	inserted := make([]float32, 25)
	for i := range inserted {
		inserted[i] = 30
	}
	truth = append(truth[:123], append(inserted, truth[123:]...)...)

	// Delete 19 rows across chunk boundaries.
	ht.DeleteRange(115, 19)
	truth = append(truth[:115], truth[115+19:]...)

	if ht.Count() != len(truth) {
		t.Fatalf("count mismatch: got %d, want %d", ht.Count(), len(truth))
	}

	// Verify exact cumulative OffsetOf and IndexAtOffset for every single row!
	var sum float32
	for i, h := range truth {
		gotY := ht.OffsetOf(i)
		if gotY != sum {
			t.Fatalf("row %d OffsetOf: got %v, want %v", i, gotY, sum)
		}
		gotIdx, gotTop := ht.IndexAtOffset(sum + h*0.5)
		if gotIdx != i || gotTop != sum {
			t.Fatalf("IndexAtOffset(%v): got (%d, %v), want (%d, %v)", sum+h*0.5, gotIdx, gotTop, i, sum)
		}
		sum += h
	}
	if ht.TotalHeight() != sum {
		t.Fatalf("TotalHeight: got %v, want %v", ht.TotalHeight(), sum)
	}

	// Test 1-step whole-chunk collapse & expand.
	beforeCollapse := ht.TotalHeight()
	ht.SetChunkCollapsed(0, true)
	if ht.TotalHeight() >= beforeCollapse {
		t.Fatalf("expected collapsed chunk to shrink total height from %v, got %v", beforeCollapse, ht.TotalHeight())
	}
	ht.SetChunkCollapsed(0, false)
	if ht.TotalHeight() != beforeCollapse {
		t.Fatalf("expected expanding chunk to restore %v, got %v", beforeCollapse, ht.TotalHeight())
	}
}

func TestComputePlacementFourEdgeAutoFlip(t *testing.T) {
	vp := style.Rect{Pos: style.V2(0, 0), Size: style.V2(1280, 720)}
	// Trigger near bottom-right corner of 1280x720 screen.
	trigger := style.Rect{Pos: style.V2(1180, 680), Size: style.V2(80, 28)}
	popup := style.V2(220, 180)

	res := ComputePlacement(trigger, popup, vp, BottomStart, 4, 8)
	if !res.Flipped || res.Placement != TopStart {
		t.Fatalf("expected BottomStart to auto-flip to TopStart near bottom edge, got %+v", res)
	}
	if res.Pos.Y != 680-4-180 {
		t.Fatalf("unexpected flipped Y: got %v, want %v", res.Pos.Y, 680-4-180)
	}
	// X must clamp inside right margin (1280 - 8 - 220 = 1052).
	if res.Pos.X != 1052 {
		t.Fatalf("expected X clamped to 1052, got %v", res.Pos.X)
	}
}

type mockFocus struct {
	focused bool
}

func (m *mockFocus) NodeID() (zero uint32) { return 0 }

func TestOverlayStackLIFOEscape(t *testing.T) {
	stack := NewOverlayStack()
	var closedOrder []string

	unregModal := stack.Push(OverlayEntry{
		Kind:       "modal",
		CloseOnEsc: true,
		TrapFocus:  true,
		OnDismiss:  func() { closedOrder = append(closedOrder, "modal") },
	})
	unregDropdown := stack.Push(OverlayEntry{
		Kind:       "dropdown",
		CloseOnEsc: true,
		OnDismiss:  func() { closedOrder = append(closedOrder, "dropdown") },
	})

	// First Escape MUST only dismiss topmost dropdown, NOT modal!
	if !stack.HandleEscape() {
		t.Fatal("expected first Escape consumed")
	}
	if len(closedOrder) != 1 || closedOrder[0] != "dropdown" {
		t.Fatalf("expected only dropdown dismissed first, got %v", closedOrder)
	}
	unregDropdown()

	// Second Escape dismisses modal.
	if !stack.HandleEscape() {
		t.Fatal("expected second Escape consumed")
	}
	if len(closedOrder) != 2 || closedOrder[1] != "modal" {
		t.Fatalf("expected modal dismissed second, got %v", closedOrder)
	}
	unregModal()

	// Third Escape returns false so game pause menu receives it!
	if stack.HandleEscape() {
		t.Fatal("expected empty OverlayStack not to consume Escape")
	}
}

func BenchmarkHeightTree100kLookup(b *testing.B) {
	ht := NewVariableHeightTree(100_000, 32)
	ht.SetRowHeight(54321, 96)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ht.IndexAtOffset(1_500_000)
	}
}
