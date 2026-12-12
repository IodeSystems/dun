package proto

import (
	"fmt"
	"strings"
)

// Summary is a timing in one line, the critical path's phases in the order
// they ran and the background ones after: "1.2s (tool servers 0.4, prompt
// 0.6, …; background: code index 0.9)". A phase under 10ms is left out of
// the line (it is in Phases). Nil-safe ("").
func (t *Timing) Summary() string {
	if t == nil {
		return ""
	}
	var fg, bg []string
	for _, p := range t.Phases {
		if p.MS < 10 {
			continue
		}
		s := p.Name + " " + Secs(p.MS)
		if p.Bg {
			bg = append(bg, s)
		} else {
			fg = append(fg, s)
		}
	}
	out := Secs(t.TotalMS) + "s"
	if len(fg) == 0 && len(bg) == 0 {
		return out
	}
	in := strings.Join(fg, ", ")
	if len(bg) > 0 {
		if in != "" {
			in += "; "
		}
		in += "background: " + strings.Join(bg, ", ")
	}
	return out + " (" + in + ")"
}

// Secs is ms in seconds, to two places under 10s, else one: "0.04",
// "1.23", "12.3".
func Secs(ms int64) string {
	if ms < 10000 {
		return fmt.Sprintf("%.2f", float64(ms)/1000)
	}
	return fmt.Sprintf("%.1f", float64(ms)/1000)
}

// Table is a timing as aligned lines, one per phase: its start, its time
// and its name; a background phase is marked. For --timings and dun doctor.
func (t *Timing) Table(indent string) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range t.Phases {
		mark := ""
		if p.Bg {
			mark = "  (background)"
		}
		fmt.Fprintf(&b, "%s+%6ss %7dms  %s%s\n", indent, Secs(p.StartMS), p.MS, p.Name, mark)
	}
	fmt.Fprintf(&b, "%s total %ss", indent, Secs(t.TotalMS))
	if t.Running != "" {
		fmt.Fprintf(&b, " (running: %s)", t.Running)
	}
	b.WriteString("\n")
	return b.String()
}
