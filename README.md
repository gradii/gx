# `gx` — Signal-Driven Declarative UI & Component Library for Go + Godot 4.7

`github.com/gradii/gx` is a zero-VDOM, zero-reflection, fine-grained Signal UI framework and component library for **Go 1.27+** and **Godot 4.7 (`graphics.gd`)**.

## Highlights

- **Unified Target (`runtime.View` + `runtime.BlockHead` in `gx/runtime`)**: Author UI either in **100% Pure Go (`gx/ui`, Option A)** or in **AOT-compiled `.gx` templates (`cmd/gx`, Option B)** — both compile to the exact same zero-VDOM `BlockHead` + `CreateWatch` instruction kernel and interoperate freely.
- **0-Alloc Steady-State & 0-CPU Hidden Suspension**: Depth-sorted topological `Tree.Flush()` (`~63 ns/op, 0 B/op, 0 allocs/op`) and schedule-time `effHidden` suspension for hidden tabs, drawers, and panels.
- **Strict Dual-Module Isolation**:
  - `github.com/gradii/gx` (root module): **100% pure Go (`CGO_ENABLED=0`)**, depending only on `github.com/gradii/signals` + Go stdlib — millisecond unit tests in `gx/gxtest`.
  - `github.com/gradii/gx/godot` (`./godot` sub-module): Godot 4.7 + `graphics.gd` host with generational slot pooling, stack-keyed `ThemeCache` variation compilation + $O(K)$ live token hot-swap, CJK IME pre-edit guard, native C++ `Tween` transitions, 4-edge auto-flip overlay placement, and the 4-stage `UIRootNode` input funnel.
- **16+ Core `T*` Components (`gx/tkit`)**: `TVBox`, `THBox`, `TBox`, `TCard`, `TSplitPane`, `TAccordion`, `TErrorBoundary`, `TButton`, `TInput`, `TNumberInput`, `TCheckbox`, `TSwitch`, `TSlider`, `TProgress`, `TTabs`/`TTab`/`TTabPanel`, `TSelect`, `TTree`, `TVirtualList` (16-way `HeightTree`, 100k+ rows), `TTable`, `TDialog`, `TPopover`, `TMenu`, `TTooltip`, `TToastViewport`, and `TRichText` (15-node strongly-typed AST + `SanitizePolicy`).

## Quick Verification

```bash
# 1. Pure-Go Core, Compiler, Headless & 16+ T* Components (CGO_ENABLED=0)
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go test -tags=sigdebug ./...
go test -race ./...
CGO_ENABLED=0 go test -bench=. -benchmem ./gxtest ./headless

# 2. Compile .gx Templates
go run ./cmd/gx generate ./...

# 3. Godot 4.7 Integration Tests & Interactive Gallery
bash ./godot/scripts/gd-test.sh
cd ./godot/examples/gallery && gd run
```
