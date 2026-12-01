package ragtable

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

func report() *proto.RagProjects {
	return &proto.RagProjects{Open: 1, MaxOpen: 4, IdleMin: 10, BudgetPct: 25, RSSMB: 410, BudgetMB: 3900, EveryMin: 60, AutoMaxMB: 1024,
		CapsFile: "/h/mcp.json", Keep: 30,
		Rows: []proto.RagProjectRow{
			{Project: "dun", Pinned: true, State: "open", Files: 3120, Bytes: 48 << 20, LastIndex: time.Now().Add(-2 * time.Minute).Unix()},
			{Project: "aw4", State: "closed", Files: -1, Bytes: 7 << 20},
		}}
}

// Numbers are right-aligned with separators and units; a closed set has no
// file count; a project never indexed says so.
func TestText_Columns(t *testing.T) {
	out := Text(report())
	lines := strings.Split(out, "\n")
	var dun, aw4 string
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "dun "):
			dun = l
		case strings.HasPrefix(l, "aw4 "):
			aw4 = l
		}
	}
	if !strings.Contains(dun, "pinned  open    3,120  48 MB  2m ago") {
		t.Errorf("dun row: %q", dun)
	}
	if !strings.Contains(aw4, "–       closed      –   7 MB  never") {
		t.Errorf("aw4 row: %q", aw4)
	}
	if !strings.Contains(out, "caps, read-only (set in /h/mcp.json") {
		t.Errorf("caps note missing:\n%s", out)
	}
}

func TestText_Empty(t *testing.T) {
	r := report()
	r.Rows = nil
	if out := Text(r); !strings.Contains(out, "no project indexed yet") {
		t.Errorf("empty state:\n%s", out)
	}
}

func TestSourceAndStageLines(t *testing.T) {
	r := proto.RagProjectRow{Project: "a", Sources: []proto.RagSourceRow{{Name: "code", On: true}, {Name: "docs", Bytes: 3 << 20}, {Name: "sessions"}, {Name: "memory", On: true}}}
	if got := SourceLine(r); got != "code on · docs off (3 MB kept) · sessions off · memory on" {
		t.Errorf("SourceLine %q", got)
	}
	if got := OffNote(r); got != "off: docs 3 MB, sessions" {
		t.Errorf("OffNote %q", got)
	}
	if OffNote(proto.RagProjectRow{Sources: []proto.RagSourceRow{{Name: "code", On: true}}}) != "" {
		t.Error("all on: no note")
	}
	st := []proto.RagStage{{Name: "embed", On: true, Model: "m"}, {Name: "segment", Effect: "rule-based", Key: "facets.segment"}, {Name: "vision", Stand: "tesseract", Key: "facets.vision"}}
	if got := StageLine(st); got != "embed: m · segment: off (rule-based) · vision: tesseract" {
		t.Errorf("StageLine %q", got)
	}
	if h := StageHints(st, "/c.json"); len(h) != 2 || !strings.Contains(h[0], "set facets.segment in /c.json") {
		t.Errorf("hints %q", h)
	}
}
