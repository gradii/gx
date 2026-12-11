package components

import (
	"strings"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// PaletteCommand describes an actionable entry in CommandPalette.
type PaletteCommand struct {
	ID       string
	Category string
	Label    string
	Shortcut string
}

type paletteRow struct {
	Cmd    PaletteCommand
	Active bool
}

type commandPaletteState struct {
	srt       *signals.Runtime
	query     *signals.Signal[string]
	activeIdx *signals.Signal[int]
}

func (u *CommandPalette) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.query = runtime.Signal(c, "")
	u.activeIdx = runtime.Signal(c, 0)
}

func (u *CommandPalette) matchingCommands() []PaletteCommand {
	q := strings.ToLower(strings.TrimSpace(u.query.Get()))
	all := u.Commands.Get()
	if q == "" {
		return all
	}
	out := make([]PaletteCommand, 0, len(all))
	for _, cmd := range all {
		if strings.Contains(strings.ToLower(cmd.Label), q) ||
			strings.Contains(strings.ToLower(cmd.Category), q) ||
			strings.Contains(strings.ToLower(cmd.ID), q) {
			out = append(out, cmd)
		}
	}
	return out
}

func (u *CommandPalette) filteredRows() []paletteRow {
	matches := u.matchingCommands()
	if len(matches) == 0 {
		return nil
	}
	idx := u.activeIdx.Get()
	if idx < 0 || idx >= len(matches) {
		idx = 0
	}
	rows := make([]paletteRow, len(matches))
	for i, cmd := range matches {
		rows[i] = paletteRow{
			Cmd:    cmd,
			Active: i == idx,
		}
	}
	return rows
}

func (u *CommandPalette) onKeyDown(ev schema.KeyEvent) {
	matches := u.matchingCommands()
	if len(matches) == 0 {
		return
	}
	cur := u.activeIdx.Get()
	if cur < 0 || cur >= len(matches) {
		cur = 0
	}
	switch ev.Key {
	case "ArrowDown":
		ev.Consume()
		u.activeIdx.Set((cur + 1) % len(matches))
	case "ArrowUp":
		ev.Consume()
		u.activeIdx.Set((cur - 1 + len(matches)) % len(matches))
	case "Enter":
		ev.Consume()
		u.runID(matches[cur].ID)
	}
}

func (u *CommandPalette) submitActive() {
	matches := u.matchingCommands()
	if len(matches) == 0 {
		return
	}
	cur := u.activeIdx.Get()
	if cur < 0 || cur >= len(matches) {
		cur = 0
	}
	u.runID(matches[cur].ID)
}

func (u *CommandPalette) runID(id string) {
	u.query.Set("")
	u.activeIdx.Set(0)
	u.Open.Set(u.srt, false)
	u.Execute.Emit(u.srt, id)
}
