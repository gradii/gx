package letprobe

import "github.com/gradii/gx/runtime"

// DerivedStats holds allocation-free value fields so steady-state @let evaluation allocates 0 B/op.
type DerivedStats struct {
	Version   int
	Title     string
	Tooltip   string
	Footer    string
	Badge     string
	Alert     bool
	ShowExtra bool
	Codes     []string
}

type statsFourBindingsState struct {
	CalcFn func() DerivedStats
}

func (u *StatsFourBindings) Init(_ *runtime.Ctx) {}

func (u *StatsFourBindings) Calc() DerivedStats {
	if u.CalcFn != nil {
		return u.CalcFn()
	}
	return DerivedStats{}
}

type crossScopePanelState struct {
	CalcFn   func() DerivedStats
	ExportFn func(int)
}

func (u *CrossScopePanel) Init(_ *runtime.Ctx) {}

func (u *CrossScopePanel) Calc() DerivedStats {
	if u.CalcFn != nil {
		return u.CalcFn()
	}
	return DerivedStats{}
}

func (u *CrossScopePanel) RecordExport(ver int) {
	if u.ExportFn != nil {
		u.ExportFn(ver)
	}
}
