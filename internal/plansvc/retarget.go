package plansvc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// A watch follows the outcome (Carl 2026-12-17; docs/decisions.md "A watch
// follows the outcome"): a tracked step names what is wanted, and its
// watch: is only the current way of checking it, so an owner changes the
// command when the thing it watched was replaced (a rebased or split PR).
// Each change of a step's watch command a save makes is kept beside the
// plan, never in it: a short history in the session directory,
// .runs/step-<id>/retargets.json (oldest first, the last RetargetKeep),
// read by the listing (the latest, TrackedStep.Retargeted). Live.sync sees
// the change, so both hosts keep it the same way.

// RetargetsName is the history's file in a watch's runs folder.
const RetargetsName = "retargets.json"

// RetargetKeep is how many changes a step's history keeps.
const RetargetKeep = 10

// retargetNote bounds the body note kept with a change.
const retargetNote = 280

// Retargets is the history of step's watch kept in session directory dir,
// oldest first (nil: none, or no dir).
func Retargets(dir, step string) []proto.Retarget {
	if dir == "" || step == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(runsDir(dir, "step-"+step), RetargetsName))
	if err != nil {
		return nil
	}
	var out []proto.Retarget
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// LatestRetarget is the last change of step's watch in dir (nil none).
func LatestRetarget(dir, step string) *proto.Retarget {
	rs := Retargets(dir, step)
	if len(rs) == 0 {
		return nil
	}
	r := rs[len(rs)-1]
	return &r
}

// recordRetarget adds r to step's history in dir, unless it is the last
// one again (a restart seeing the same change: from the command its last
// good run kept).
func recordRetarget(dir, step string, r proto.Retarget) {
	if dir == "" || step == "" || r.From == r.To {
		return
	}
	rs := Retargets(dir, step)
	if n := len(rs); n > 0 && rs[n-1].From == r.From && rs[n-1].To == r.To {
		return
	}
	rs = append(rs, r)
	if len(rs) > RetargetKeep {
		rs = rs[len(rs)-RetargetKeep:]
	}
	rd := runsDir(dir, "step-"+step)
	if os.MkdirAll(rd, 0o700) != nil {
		return
	}
	if b, err := json.MarshalIndent(rs, "", "  "); err == nil {
		_ = fsutil.WriteAtomic(filepath.Join(rd, RetargetsName), b, 0o600)
	}
}

// retargetOf is the change of a step's watch from old to cmd at now, with
// the step body's last paragraph as its note.
func retargetOf(old, cmd, body string, now time.Time) proto.Retarget {
	return proto.Retarget{From: old, To: cmd, At: now.UTC().Format(time.RFC3339), Note: lastParagraph(body, retargetNote)}
}

// lastParagraph is s's last paragraph, folded and cut to n runes.
func lastParagraph(s string, n int) string {
	ps := strings.Split(strings.TrimSpace(s), "\n\n")
	return foldCut(ps[len(ps)-1], n)
}

// foldCut is s with its space folded, cut to n runes with an ellipsis.
func foldCut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// ShortTarget is a watch command as a listing names it: its space folded,
// cut to 40 runes.
func ShortTarget(cmd string) string { return foldCut(cmd, 40) }
