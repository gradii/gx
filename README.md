# `gx` — Signal-Driven Declarative UI & Component Library for Go 1.27+ & Godot 4.8

`github.com/gradii/gx` is a zero-VDOM, zero-reflection, fine-grained Signal UI framework and component library for **Go 1.27+** and **Godot 4.8 (`graphics.gd`)**.

> **AI / LLM Reference**: See [`llms.txt`](./llms.txt) for the complete AI coding assistant, `.gx` template grammar, static `GX1001`–`GX1008` analyzer, and Godot 4.8 host integration guide.

## Retained visibility with @show

Use @show for panels and tabs that repeatedly open and close. It mounts every
branch once, hides inactive branches, and suspends their reactive watches. When a
branch becomes visible, pending updates are applied before showing it. Switching
adds no container nodes and creates/frees no component instances.

    @show u.Open.Get() {
        <InventoryPanel Store={u.Store.Get()} />
    } @else if u.ShowHelp.Get() {
        <HelpPanel />
    } @else {
        <Label text="Choose a panel" />
    }

The first matching branch is visible. Pure Go uses
ui.Show(open, panel).ElseIf(help, helpPanel).Else(fallback).

Use @if / ui.When when a false condition should destroy a component, defer its
initialization, or guard setup that requires a non-nil model. @show runs setup for
inactive branches too, so it supplements @if without changing its semantics.
Reactive watches and AfterRender hooks suspend while hidden, whereas Ctx.Effect
subscriptions remain active until the enclosing scope is destroyed.
Structural enter/leave holds apply to @if; @show changes visibility immediately,
and any @transition enter animation on a widget inside @show starts on initial mount.
A retained panel still needs loading-time initialization and a rendered frame to
warm assets, fonts, and shaders before its first interactive opening.

The Godot host batches ThemeCache changes during MountApp and App.Flush, emits
one shared Theme notification per update batch, and skips unchanged palette
updates (including custom tokens). Custom hosts may use nested BeginUpdate /
EndUpdate pairs.

## Highlights

- **Dual-Track Isomorphic Target (`runtime.View` + 104-Byte `runtime.BlockHead`)**: Author UI either in **100% Pure Go (`gx/ui`)** or in **AOT-compiled `.gx` single-file templates (`cmd/gx`)** — both compile to the exact same zero-VDOM `BlockHead` + `CreateWatch` instruction kernel and interoperate seamlessly.
- **Zero-Alloc Value/Model Type Unions & AOT `With*` Builders**: Go 1.27 generic union methods (`Elem.Text(sigOrLitOrFn)`, `Elem.ModelText(sig)`, `TButton{}.WithLabel(...).WithClick(...)`) keep static literals on a `0`-closure, `0`-Watch fast path while unifying signals, computed values, and closures under a single method name.
- **0-Alloc Steady-State & 0-CPU Idle/Hidden Suspension**: Depth-sorted topological `Tree.Flush()` (`~60 ns/op, 0 B/op, 0 allocs/op`), schedule-time `effHidden` suspension for hidden tabs/panels, and edge-triggered Godot wakeup (`SetProcess(false)` across idle frames).
- **100% Native Godot 4.8 C++ `Tween` Choreography (`gx/anim`)**: Declarative `@transition` (with two-phase `Slot`-bound `Leave` animations on `@if`/`@for`), zero-flush `@tween:<prop>` live property interpolation, and imperative `ControlHandle.Tween` (`Chain`, `Parallel`, `Pulse`, `Shake`) executed entirely by Godot's C++ `SceneTree` (`0` per-frame CGo callbacks).
- **Angular CDK Portals, Multi-Overlay `FocusTrap` & Keyboard Shortcuts**:
  - `gx/portal`: 1:1 port of `@angular/cdk/portal` (`ComponentPortal[T]`, `TemplatePortal[C]`, `NodePortal`, `HostOutlet`, `<PortalTemplate>`, `<PortalOutlet>`) plus imperative `headless.OpenOverlay[R]` with typed close results.
  - `gx/headless` & Godot 4.8 Accessibility: Live scene-tree `FocusablesIn` modal+popover `Tab` focus trapping, Godot 4.8 `SetFocusBehaviorRecursive` background inertness (`SetInert`), WAI-ARIA roving tabindex (`TTabs`) & typeahead (`TMenu`/`TSelect`), `ariaLabel`/`ariaDescription`/`ariaLive`, and component-scoped `ShortcutRegistry` (`CmdOrCtrl+K` with US physical-key fallback for non-Latin input layouts).
- **Built-In Zero-Dependency Static Role-Flow Analyzer (`gx check`)**: Pure Go stdlib `go/types` + in-memory `.gx` `SourceMap` analyzer enforcing 7 deterministic reactive, DI, repeater-key, slice-signal, and concurrency rules (`GX1001`–`GX1008`) at `0` false positives.
- **Single Module with Package-Level Host Isolation (`github.com/gradii/gx`)**:
  - Core UI, compiler, CLI/LSP, and `gx/gxtest` packages are **100% pure Go (`CGO_ENABLED=0`)** with zero `graphics.gd` imports — enabling sub-millisecond headless unit tests, standard Delve debugging, and `GOOS=js GOARCH=wasm` execution.
  - `github.com/gradii/gx/godot` (`./godot` package in the same module): Godot 4.8 + `graphics.gd` host with generational slot pooling, stack-keyed `ThemeCache` ($O(K)$ live token hot-swap), CJK IME pre-edit deferral, 4-edge auto-flip popup anchoring, and the 4-stage `UIRootNode` input funnel.

---

## Dual-Track Authoring

### Option A — Pure Go (`gx/ui` + `gx/tkit`)

```go
func CounterCard() runtime.View {
	return ui.Comp("CounterCard", func(c *runtime.Ctx) runtime.View {
		count := runtime.Signal(c, 0)
		headless.BindShortcut(c, "CmdOrCtrl+K", func() { count.Set(0) })

		return tkit.TCard{}.
			WithTitle("Pure-Go Reactive Card").
			WithChildren(
				ui.Text(func() string { return fmt.Sprintf("Count: %d", count.Get()) }),
				ui.ProgressBar().
					TweenValue(func() float64 { return float64(count.Get() % 100) }, 180*time.Millisecond, anim.TransCubic),
				tkit.TButton{}.
					WithLabel("Increment").
					WithVariant(tkit.VariantPrimary).
					WithClick(func() { count.Set(count.Get() + 1) }),
			)
	})
}
```

### Option B — AOT `.gx` Single-File Templates (`cmd/gx`)

```html
package hud

import "fmt"

component (u *MeterCard) MeterCard(
	in Title: string = "Reactor",
	model Level: float64 = 50.0,
	out Triggered(level float64),
) {
	<style>
		.card { padding: 12; radius: 8; bg: $surface.card; border: 1 $border.default; }
		.warn { border: 1 $danger; }
	</style>

	@let danger = u.Level.Get() >= 85.0
	<VBox class="card" class:warn={danger} gap=8>
		<Label text={fmt.Sprintf("%s: %.0f%%", u.Title.Get(), u.Level.Get())} />
		<ProgressBar value={u.Level.Get()} @tween:value="180ms cubic" ariaLabel={u.Title.Get()} expand="h" />
		<HSlider model:Value={u.Level} minValue=0 maxValue=100 step=1 />
		@if danger {
			<Button text="Vent Pressure" @transition:fade=140ms @Click={u.Triggered.Emit(m.Runtime(), u.Level.Get())} />
		}
	</VBox>
}
```

---

## Static Role-Flow Analyzer (`gx check`)

`gx check` compiles `.gx` templates **in memory** (without writing `*_gx.go` files), maps diagnostics back to `.gx:line:col`, and verifies Go + `.gx` code against 8 deterministic rules:

| Rule | Description |
|---|---|
| `GX1001` | Direct `.Get()` or `fmt.Sprint*`/`Printf` on a `Signal`/`In`/`Model` during one-time `roleSetup` (wrap intentional snapshots in `Runtime().UntrackDo`) |
| `GX1002` | Mutating a `Signal`/`LinkedSignal`/`Model` or emitting `Out`/`Action` inside a read-only tracked computation (`NG0600`) |
| `GX1003` | Calling constructor-only `Token.Provide*`/`Inject*` or `Ctx.After*Render` outside `roleSetup`/`roleFactory` (`NG0203`) |
| `GX1004` | Allocating `Signal`/`SliceSignal`/`Computed`/`LinkedSignal`/`Effect`/`NewRef` inside a tracked read-only closure |
| `GX1006` | Constant repeater key (`NG0955`) or taking `&item` address of a local value variable in `ui.For` / `@for (...; track ...)` |
| `GX1007` | Creating a slice or map `Signal` without `runtime.SliceSignal` or explicit `signals.SignalOptions{Equal: ...}` |
| `GX1008` | Accessing main-thread `Signal`/`In`/`Model`/`Host`/`ControlHandle`/`Ref` from a background goroutine without `Runtime().ScheduleAsync` |
| `GX1009` | Explicit `mouseFilter="ignore"` (`style.MouseIgnore`) combined with pointer events (`@Click`, `@PointerEnter`, etc.), `tooltip`, or `focusMode="click"` on the same element |

Explicit per-line suppression (for intentional negative panic tests) requires an explicit rule code: `//gx:ignore GX1002`.

---

## CLI & Verification

```bash
# 1. Format, Static Role-Flow Vet & AOT Codegen (.gx -> *_gx.go)
GOWORK=off CGO_ENABLED=0 go run ./cmd/gx fmt -l ./...
GOWORK=off CGO_ENABLED=0 go run ./cmd/gx check -tests ./...
GOWORK=off CGO_ENABLED=0 go run ./cmd/gx generate ./...

# 2. Full Pure-Go CI Suite (vet, default/sigdebug/-race tests, js/wasm tests, all builds)
bash .cnb/ci.sh all

# 3. 0-Alloc Steady-State Benchmarks
GOWORK=off CGO_ENABLED=0 go test -run='^$' -bench=. -benchmem ./gxtest ./headless

# 4. Godot 4.8 Headless Integration Tests & Interactive Gallery
bash ./examples/scripts/gd-test.sh
cd ./examples/gallery && go tool gd run
```
