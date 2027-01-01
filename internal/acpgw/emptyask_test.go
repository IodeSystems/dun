package acpgw

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
)

// Runtime capture for i_1mahwqxa6e2yzp9t92j697: a session/new left
// never written. It records every surface a reload reads, from a live
// gateway, not from hand-built rows: the log lines, loggedSessions
// (held vs dropped), modelSource's row, the side bar's activity, and
// the derived asks fed the captured gateway row beside a dund idle row.
func TestEmptySessionNewReloadSurfaces(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, nil)
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	// Nothing written: no prompt, no load, no rename.

	// 1. Gateway log lines for the session.
	lines := logLines(t, home, sid)
	t.Logf("log lines (%d): %v", len(lines), lines)
	joined := strings.Join(lines, "\n")
	for _, bad := range []string{"session_info_update", "user_message_chunk", `"plan"`, "session/prompt"} {
		if strings.Contains(joined, bad) {
			t.Errorf("log holds %q for a never-written session: %v", bad, lines)
		}
	}

	// 2. loggedSessions while held, then modelSource's row.
	rows, empty := g.s.loggedSessions()
	var held *loggedSession
	for i := range rows {
		if rows[i].SessionID == sid {
			held = &rows[i]
		}
	}
	if held == nil {
		t.Fatalf("held session not in loggedSessions: rows=%v empty=%v", rows, empty)
	}
	t.Logf("held row: %+v", *held)
	// empty is the internal no-message flag: set here, but Live keeps
	// the row in loggedSessions (sessions.go:290 drops only non-held).
	if !held.Live || held.Title != "" || held.Prompt != "" || held.Last != "" || !held.empty {
		t.Errorf("held row defeats notAsked: Live=%v Title=%q Prompt=%q Last=%q empty=%v", held.Live, held.Title, held.Prompt, held.Last, held.empty)
	}
	in := g.s.modelSource(context.Background())
	var gwRow *proto.ModelSession
	for i := range in.Sessions {
		if in.Sessions[i].ID == "fake:"+sid {
			gwRow = &in.Sessions[i]
		}
	}
	if gwRow == nil {
		t.Fatalf("modelSource has no row for the held session: %+v", in.Sessions)
	}
	t.Logf("gateway model row: %+v", *gwRow)
	if gwRow.Title != "" || gwRow.Prompt != "" || gwRow.Last != "" || gwRow.Activity != "your-turn" || !gwRow.Attached {
		t.Errorf("gateway row defeats notAsked: %+v", *gwRow)
	}

	// 3. sideTrack state: held livePatch and a cold scanSide of the log.
	if p := g.s.livePatchOf(t, sid); p.Activity != "your-turn" {
		t.Errorf("held sidePatch activity %q, want your-turn", p.Activity)
	}
	if tr := scanSide(filepath.Join(home, "logs", "fake", logFileName(sid)), mustSize(t, home, sid)); tr.plan != 0 || tr.activity(false, false, false) != "your-turn" {
		t.Errorf("scanSide of empty log: plan=%d activity=%q, want plan=0 your-turn", tr.plan, tr.activity(false, false, false))
	}

	// Derive fed the captured gateway row beside a dund idle Runs row
	// (the two-source shape), and gateway-only: no ask either way.
	dundRow := proto.ModelSession{ID: sid, Workspace: cwd, Runs: true, State: proto.SessionIdle}
	derived := hostmodel.Derive(map[string]proto.ModelInput{
		"dund":    {Sessions: []proto.ModelSession{dundRow}},
		"gateway": {Sessions: []proto.ModelSession{*gwRow}},
	}, hostmodel.Options{})
	for _, r := range derived {
		if r.Type == proto.RecChat {
			if c, err := r.Chat(); err == nil && c.Ask != nil {
				t.Errorf("two-source derivation drew an ask from captured rows: %+v", c)
			}
		}
	}
	// Gateway-only: a chat record draws, but no ask.
	for _, r := range hostmodel.Derive(map[string]proto.ModelInput{"gateway": {Sessions: []proto.ModelSession{*gwRow}}}, hostmodel.Options{}) {
		if r.Type == proto.RecChat {
			if c, err := r.Chat(); err == nil && c.Ask != nil {
				t.Errorf("gateway-only derivation drew an ask from captured row: %+v", c)
			}
		}
	}

	// 4. Reload after the gateway drops the session: the small empty
	// log is discarded by loggedSessions, so modelSource has no row.
	g.stop()
	g2 := newHomeServer(t, home, nil)
	rows2, empty2 := g2.s.loggedSessions()
	for _, r := range rows2 {
		if r.SessionID == sid {
			t.Errorf("dropped empty session listed after restart: %+v", r)
		}
	}
	foundEmpty := false
	for _, r := range empty2 {
		if r.SessionID == sid {
			foundEmpty = true
		}
	}
	if !foundEmpty {
		t.Errorf("dropped empty session not counted in empty: rows=%v empty=%v", rows2, empty2)
	}
	in2 := g2.s.modelSource(context.Background())
	for _, r := range in2.Sessions {
		if r.ID == "fake:"+sid {
			t.Errorf("modelSource keeps a row for a dropped empty session: %+v", r)
		}
	}
}

// livePatchOf reads a held session's livePatch under its agent lock.
func (s *Server) livePatchOf(t *testing.T, sid string) sidePatch {
	t.Helper()
	a := s.agent("fake")
	a.mu.Lock()
	defer a.mu.Unlock()
	ss := a.sessions[sid]
	if ss == nil {
		t.Fatalf("session %s not held", sid)
	}
	return s.livePatch(a, ss, nil)
}

func mustSize(t *testing.T, home, sid string) int64 {
	t.Helper()
	fi, err := os.Stat(filepath.Join(home, "logs", "fake", logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// The defeats, discriminating: each input below DOES defeat notAsked
// (the derivation draws done), so the clean capture above is a real
// negative, not a gate that never fires. Which one a live producer
// supplies is the open question the capture leaves to the dun agent.
func TestEmptySessionDefeatsAreDiscriminating(t *testing.T) {
	t.Parallel()
	base := func() proto.ModelSession {
		return proto.ModelSession{ID: "n1", Workspace: "/w/recipes", Runs: true, State: proto.SessionIdle}
	}
	drawsDone := func(name string, mutate func(*proto.ModelSession)) {
		t.Helper()
		r := base()
		mutate(&r)
		recs := hostmodel.Derive(map[string]proto.ModelInput{"dund": {Sessions: []proto.ModelSession{r}}}, hostmodel.Options{})
		for _, rec := range recs {
			if rec.Type == proto.RecChat {
				if c, err := rec.Chat(); err == nil && c.Ask != nil {
					if c.Ask.State != proto.AskDone {
						t.Errorf("%s: ask state %q, want done", name, c.Ask.State)
					}
					return
				}
			}
		}
		t.Errorf("%s: no ask drawn, want done", name)
	}
	drawsDone("title other than folder", func(r *proto.ModelSession) { r.Title = "Welcome note" })
	drawsDone("prompt", func(r *proto.ModelSession) { r.Prompt = "fix it" })
	drawsDone("last", func(r *proto.ModelSession) { r.Last = "hi" })
	// A plan in the listing defeats notAsked; a finished one draws done.
	plan := proto.OpenPlan{Session: "n1", Workspace: "/w/recipes", Steps: []proto.OpenPlanStep{{ID: "1", Title: "x", Status: "done"}}}
	recs := hostmodel.Derive(map[string]proto.ModelInput{"dund": {
		Sessions: []proto.ModelSession{base()},
		Listing:  proto.PlanListing{Finished: []proto.OpenPlan{plan}},
	}}, hostmodel.Options{})
	found := false
	for _, rec := range recs {
		if rec.Type == proto.RecChat {
			if c, err := rec.Chat(); err == nil && c.Ask != nil {
				found = true
				if c.Ask.State != proto.AskDone {
					t.Errorf("finished plan: ask state %q, want done", c.Ask.State)
				}
			}
		}
	}
	if !found {
		t.Error("finished plan: no ask drawn")
	}
}
