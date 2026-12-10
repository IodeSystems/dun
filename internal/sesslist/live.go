package sesslist

import (
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// The live table: the sessions dund runs, every workspace, with each one's
// clients, what its engine does, the editor prompts waiting and its last
// event; SPINNING where an editor waits on a turn dun does not run
// (proto.SessionSummary.Spinning). The TUI's /sessions screen
// (internal/tui/sessionsview.go) lays its rows out with LiveHeader, LiveRow
// and LiveDetail; dund's /sessions (internal/dund/commands.go) answers with
// LiveText, the same rows as text.

// IsLive: an engine runs it or a client follows it.
func IsLive(s proto.SessionSummary) bool {
	return s.Running || len(s.Clients) > 0 || s.Attached > 0
}

// The live table's column widths.
const liveIDW, liveStateW, liveClientW, livePendW, liveEventW = 16, 7, 22, 9, 18

// LiveHeader is the live table's head, over LiveRow's columns.
func LiveHeader() string {
	return textfmt.Pad("session", liveIDW) + "  " + textfmt.Pad("status", liveStateW) + "  " +
		textfmt.Pad("clients", liveClientW) + "  " + textfmt.Pad("pending", livePendW) + "  " + "last event"
}

// LiveRow is one session's row in the live table, its ages measured at now.
func LiveRow(s proto.SessionSummary, now time.Time) string {
	state := s.State
	if state == "" {
		state = "stopped"
		if s.Running {
			state = "running"
		}
	}
	n, since := s.Pending()
	pend := "-"
	if n > 0 {
		pend = fmt.Sprint(n)
		if !since.IsZero() {
			pend += " (" + Dur(now.Sub(since)) + ")"
		}
	}
	line := textfmt.Pad(textfmt.ClipRune(s.ID, liveIDW), liveIDW) + "  " + textfmt.Pad(state, liveStateW) + "  " +
		textfmt.Pad(textfmt.ClipRune(ClientsText(s.Clients), liveClientW), liveClientW) + "  " +
		textfmt.Pad(pend, livePendW) + "  " + textfmt.Pad(EventText(s.LastEvent, s.LastEventAt, now), liveEventW)
	if s.Spinning(now) {
		line += "  SPINNING"
	}
	return strings.TrimRight(line, " ")
}

// LiveDetail is what goes under a row: the workspace, when the model last
// answered and the last file edited, and the last request (clipped to fit
// width).
func LiveDetail(s proto.SessionSummary, tail harness.SessionTail, now time.Time, width int) []string {
	out := []string{TildeDir(s.Workspace)}
	if !tail.LLMAt.IsZero() || tail.Edited != "" {
		out = append(out, "llm: "+Age(tail.LLMAt, now)+" · last edit: "+EditText(tail.Edited, s.Workspace))
	}
	if a := textfmt.OneLine(tail.Ask); a != "" {
		out = append(out, "last request: "+textfmt.ClipRune(a, max(20, width-20)))
	}
	return out
}

// LiveTail reads the end of a session's transcript, for LiveDetail.
func LiveTail(s proto.SessionSummary) harness.SessionTail {
	return harness.ReadSessionTail(harness.RootDir(s.Workspace), s.ID)
}

// liveTextWidth is the width LiveText clips the last request to.
const liveTextWidth = 100

// LiveText is the live table as plain text, the TUI's /sessions screen for
// a client with no screens: the live sessions in list, each row with its
// detail indented under it, self (the session asking) marked •, and a last
// line counting the sessions listed that are not live. tail reads a
// session's transcript end; nil reads none.
func LiveText(list []proto.SessionSummary, self string, now time.Time, tail func(proto.SessionSummary) harness.SessionTail) string {
	var b strings.Builder
	n, other := 0, 0
	for _, s := range list {
		if !IsLive(s) {
			other++
			continue
		}
		if n == 0 {
			b.WriteString(LiveHeader() + "\n")
		}
		n++
		row := LiveRow(s, now)
		if s.ID == self {
			// In the id's padding, so the columns stay put; an id that
			// fills its column takes the mark after it.
			if r, ok := strings.CutPrefix(row, s.ID+" "); ok {
				row = s.ID + "•" + r
			} else {
				row = strings.Replace(row, s.ID, s.ID+"•", 1)
			}
		}
		b.WriteString(row + "\n")
		var t harness.SessionTail
		if tail != nil {
			t = tail(s)
		}
		for _, d := range LiveDetail(s, t, now, liveTextWidth) {
			b.WriteString("    " + d + "\n")
		}
	}
	if n == 0 {
		b.WriteString("No session has an engine or a client now.\n")
	}
	if other > 0 {
		fmt.Fprintf(&b, "%s stopped or saved: `dun sessions --all` lists them\n", textfmt.Plural(other, "other session"))
	}
	return strings.TrimRight(b.String(), "\n")
}
