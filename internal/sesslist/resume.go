package sesslist

import (
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/textfmt"
)

// resumeAskW is the width ResumeText clips the last request to.
const resumeAskW = 60

// ResumeText is dund's bare /resume (internal/dund/commands.go): the rows
// Collect gives for one workspace as text, one line each, newest first,
// with the TUI picker's columns: the id (self marked •), the status, when
// it was last active and the last request. total counts the rows Collect
// found, past the ones listed.
func ResumeText(rows []Row, total int, self string, now time.Time) string {
	if len(rows) == 0 {
		return "no saved sessions in this workspace yet"
	}
	idW := len("session")
	for _, r := range rows {
		idW = max(idW, len(r.ID)+1)
	}
	var b strings.Builder
	b.WriteString(textfmt.Pad("session", idW) + "  " + textfmt.Pad("status", 7) + "  " + textfmt.Pad("active", 8) + "  last request\n")
	for _, r := range rows {
		id := r.ID
		if id == self {
			id += "•"
		}
		ask := textfmt.OneLine(r.Last)
		if ask == "" {
			ask = "-"
		}
		b.WriteString(textfmt.Pad(id, idW) + "  " + textfmt.Pad(r.StatusText(), 7) + "  " +
			textfmt.Pad(Age(r.LastActive, now), 8) + "  " + textfmt.ClipRune(ask, resumeAskW) + "\n")
	}
	if total > len(rows) {
		fmt.Fprintf(&b, "…%d more: `dun sessions -n 0` lists them\n", total-len(rows))
	}
	return strings.TrimRight(b.String(), "\n")
}
