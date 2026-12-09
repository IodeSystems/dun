package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// pathPick is enter on a /file row (Carl 2026-12-09): a picker under the row
// for where the path is set, what the tools may do in it, and on or off.
//
//	↑/↓ tab     the field: scope, mode, on/off
//	←/→ space   that field's next value
//	enter       apply at the scope picked; esc drops it
//
// It opens on what decides the row now (its scope, else the session), and
// sends only what differs from that: picking another scope sets both there.
type pathPick struct {
	name          string
	field         int // pickScope, pickMode or pickOn
	scope, mode   int // into pickScopes, pickModes
	on            bool
	from, wasMode int // what the row was, to send only the change
	wasOn         bool
}

const (
	pickScope = iota
	pickMode
	pickOn
	pickFields
)

var (
	pickScopes = []string{"session", "project", "global"}
	pickModes  = []string{"read", "write"}
	modeWords  = []string{"read only", "read and write"}
)

// openPathPick opens r's picker, its body under the row.
func (m *tuiModel) openPathPick(v *switchListView, r *switchRow) {
	p := &pathPick{name: r.name, on: r.on}
	for i, s := range pickScopes {
		if s == r.from {
			p.scope = i
		}
	}
	if strings.HasPrefix(r.source, "read and write") {
		p.mode = 1
	}
	p.from, p.wasMode, p.wasOn = p.scope, p.mode, p.on
	v.pick = p
	m.pg.open[m.pg.cur] = true
	m.syncPager()
}

// pathPickKey is a key while the picker is open: it has them all.
func (m *tuiModel) pathPickKey(v *switchListView, k string) {
	p := v.pick
	switch k {
	case "up", "shift+tab":
		p.field = (p.field + pickFields - 1) % pickFields
	case "down", "tab":
		p.field = (p.field + 1) % pickFields
	case "left", "right", "space":
		d := 1
		if k == "left" {
			d = -1
		}
		switch p.field {
		case pickScope:
			p.scope = (p.scope + len(pickScopes) + d) % len(pickScopes)
		case pickMode:
			p.mode = 1 - p.mode
		case pickOn:
			p.on = !p.on
		}
	case "enter":
		m.applyPathPick(p)
		fallthrough
	case "esc":
		v.pick = nil
		m.pg.open[m.pg.cur] = false
	}
	m.syncPager()
}

// applyPathPick sends what the picker changed, at the scope it names.
func (m *tuiModel) applyPathPick(p *pathPick) {
	moved, scope := p.scope != p.from, pickScopes[p.scope]
	if p.on != p.wasOn || moved {
		if !m.proc.controlCmd("switches", "paths "+map[bool]string{true: "on", false: "off"}[p.on]+" "+p.name+" --"+scope) {
			m.flashText, m.flashUntil = "no engine right now — /reconnect first", time.Now().Add(flashFor)
			return
		}
	}
	if p.mode != p.wasMode || moved {
		m.fileTableCmd("mode " + p.name + " " + pickModes[p.mode] + " --" + scope)
	}
}

// rows draws the picker at w: a row per field, the value picked in
// brackets, the field with the keys marked; the buttons under it, apply on
// the right.
func (p *pathPick) rows(w int) []string {
	field := func(i int, label string, vals []string, at int) string {
		mark := "  "
		if p.field == i {
			mark = stSel.Render("▸ ")
		}
		parts := make([]string, len(vals))
		for j, s := range vals {
			if j == at {
				parts[j] = stSel.Render("[" + s + "]")
			} else {
				parts[j] = StDim.Render(" " + s + " ")
			}
		}
		return mark + StDim.Render(fmt.Sprintf("%-7s", label)) + strings.Join(parts, " ")
	}
	on := 1
	if p.on {
		on = 0
	}
	out := []string{
		field(pickScope, "scope", pickScopes, p.scope),
		field(pickMode, "mode", modeWords, p.mode),
		field(pickOn, "switch", []string{"on", "off"}, on),
	}
	// The buttons end where the widest field does, not at the screen's edge.
	right := 0
	for _, r := range out {
		right = max(right, ansi.StringWidth(r))
	}
	buttons := StDim.Render("esc cancel") + "   " + stSel.Render("enter apply")
	out = append(out, strings.Repeat(" ", max(0, min(w, right)-ansi.StringWidth(buttons)))+buttons)
	return out
}

// hint is the status line while the picker is open.
func (p *pathPick) hint(narrow bool) string {
	if narrow {
		return "↑↓ field · ←→ value · esc · ⏎ apply"
	}
	return "↑/↓ field · ←/→ value · esc cancel · enter apply at the scope picked"
}
