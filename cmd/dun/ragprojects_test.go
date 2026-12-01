package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// fakePsDund answers ps with list on a socket in a temp dir and returns the
// socket's path.
func fakePsDund(t *testing.T, list *proto.ProcsList) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var cmd map[string]any // the ps command
				_ = json.NewDecoder(c).Decode(&cmd)
				ev := proto.NewEvent(list)
				ev.Re = "ps"
				_ = json.NewEncoder(c).Encode(ev)
			}()
		}
	}()
	return sock
}

type fakeIndexLink struct {
	harness.RagLink
	got proto.RagIndex
}

func (f *fakeIndexLink) Index(_ context.Context, q proto.RagIndex) (*proto.RagIndexed, error) {
	f.got = q
	r := &proto.RagIndexed{Project: q.Project}
	r.Queued, r.Removed, r.Current = 1200, 3, 40
	return r, nil
}

func ragFixture(t *testing.T) (ws, other string, link *fakeIndexLink) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	ws, other = fsutil.Canon(t.TempDir()), fsutil.Canon(t.TempDir())
	ws, other = filepath.Join(ws, "alpha"), filepath.Join(other, "beta")
	for _, d := range []string{ws, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	list := &proto.ProcsList{Sessions: []proto.ProcSession{{ID: "s1", Workspace: other, Project: harness.ProjectSlug(other)}},
		Rag: &proto.ProcRag{Sets: &proto.ProcRagSets{Open: 1, Max: 4, IdleCloseMin: 10, BudgetPct: 25, RSSMB: 400, BudgetMB: 3900,
			Projects: []proto.ProcRagProject{
				{Project: "alpha", State: "open", Files: 3120, Bytes: 48 << 20, LastIndex: now.Add(-2 * time.Minute),
					SourceBytes: map[string]int64{"code": 40 << 20, "docs": 8 << 20, "memory": 1 << 20}},
				{Project: "beta", State: "closed", Files: -1, Bytes: 7 << 20, LastIndex: now.Add(-3 * time.Hour)},
				{Project: "gamma", State: "closed", Files: -1, Bytes: 1 << 20},
			}}}}
	oldSock, oldLink := ragSocket, ragLinkFor
	sock := fakePsDund(t, list)
	link = &fakeIndexLink{}
	ragSocket = func() string { return sock }
	ragLinkFor = func() harness.RagLink { return link }
	t.Cleanup(func() { ragSocket, ragLinkFor = oldSock, oldLink })
	return ws, other, link
}

func TestRagProjectsReport_RowsAndOrder(t *testing.T) {
	ws, other, _ := ragFixture(t)
	rep := ragProjectsReport(ws)
	var names []string
	for _, r := range rep.Rows {
		names = append(names, r.Project)
	}
	// This session's project first, then the others; a closed one with no
	// known directory has none.
	if strings.Join(names, ",") != "alpha,beta,gamma" || rep.Rows[0].Root != ws || rep.Rows[1].Root != other || rep.Rows[2].Root != "" {
		t.Fatalf("rows %v: %+v", names, rep.Rows)
	}
	if rep.Down || rep.Open != 1 || rep.MaxOpen != 4 || rep.Keep != 30 || rep.CapsFile != mcpserver.UserServersFile() {
		t.Fatalf("report %+v", rep)
	}
}

func TestRagProjectsText_ForOtherClients(t *testing.T) {
	ws, _, _ := ragFixture(t)
	ev := ragProjectsReply(context.Background(), ws, "").(*proto.ControlEvent)
	for _, want := range []string{"project  pin", "alpha", "3,120", "48 MB", "caps, read-only (set in", "max_open 4"} {
		if !strings.Contains(ev.Message, want) {
			t.Errorf("text lacks %q:\n%s", want, ev.Message)
		}
	}
}

func TestRagProjectsPinUnpin(t *testing.T) {
	ws, other, _ := ragFixture(t)
	msg := ragProjectsOp(context.Background(), ws, []string{"pin", "beta"})
	if !strings.Contains(msg, "pinned beta") || !strings.Contains(msg, "every 60 min") || !strings.Contains(msg, mcpserver.UserServersFile()) {
		t.Errorf("pin says %q", msg)
	}
	if g := mcpserver.LoadRagGlobal(); g == nil || len(g.Pinned) != 1 || g.Pinned[0] != other {
		t.Fatalf("pinned %+v", g)
	}
	if rep := ragProjectsReport(ws); !rep.Rows[1].Pinned {
		t.Errorf("beta not shown pinned: %+v", rep.Rows)
	}
	if msg := ragProjectsOp(context.Background(), ws, []string{"pin", "beta"}); !strings.Contains(msg, "already pinned") {
		t.Errorf("second pin: %q", msg)
	}
	if msg := ragProjectsOp(context.Background(), ws, []string{"unpin", "beta"}); !strings.Contains(msg, "unpinned beta") {
		t.Errorf("unpin says %q", msg)
	}
	if g := mcpserver.LoadRagGlobal(); len(g.Pinned) != 0 {
		t.Fatalf("still pinned: %+v", g.Pinned)
	}
	// A project with no known directory cannot be pinned, and says why.
	if msg := ragProjectsOp(context.Background(), ws, []string{"pin", "gamma"}); !strings.Contains(msg, "no directory is known") {
		t.Errorf("gamma: %q", msg)
	}
}

func TestRagProjectsIndexNow(t *testing.T) {
	ws, other, link := ragFixture(t)
	msg := ragProjectsOp(context.Background(), ws, []string{"index", "beta"})
	if link.got.Root != other || link.got.Project != "beta" || !strings.Contains(msg, "1,200 files queued") {
		t.Errorf("index sent %+v, said %q", link.got, msg)
	}
}

func TestRagProjectsKeepScopes(t *testing.T) {
	ws, other, _ := ragFixture(t)
	if msg := ragProjectsOp(context.Background(), ws, []string{"keep", "60"}); !strings.Contains(msg, "60 days for every project") {
		t.Errorf("global: %q", msg)
	}
	if mcpserver.SessionKeepDays(ws) != 60 || mcpserver.SessionKeepDays(other) != 60 {
		t.Fatalf("global keep not in force: %d %d", mcpserver.SessionKeepDays(ws), mcpserver.SessionKeepDays(other))
	}
	if msg := ragProjectsOp(context.Background(), ws, []string{"keep", "7", "--project", "beta"}); !strings.Contains(msg, "7 days for that project") {
		t.Errorf("project: %q", msg)
	}
	if mcpserver.SessionKeepDays(other) != 7 || mcpserver.SessionKeepDays(ws) != 60 {
		t.Fatalf("project keep leaked: beta %d, alpha %d", mcpserver.SessionKeepDays(other), mcpserver.SessionKeepDays(ws))
	}
	if rep := ragProjectsReport(other); rep.KeepProject != 7 || rep.KeepGlobal != 60 {
		t.Errorf("report keep: %+v", rep)
	}
	if msg := ragProjectsOp(context.Background(), ws, []string{"keep", "0"}); !strings.Contains(msg, "1 to 3650") {
		t.Errorf("bad days: %q", msg)
	}
	ragProjectsOp(context.Background(), ws, []string{"keep", "unset"})
	if mcpserver.SessionKeepDays(ws) != 30 {
		t.Errorf("unset: %d", mcpserver.SessionKeepDays(ws))
	}
}

func TestRagProjectsDundDown(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	old := ragSocket
	ragSocket = func() string { return filepath.Join(t.TempDir(), "none.sock") }
	t.Cleanup(func() { ragSocket = old })
	ws := t.TempDir()
	rep := ragProjectsReport(ws)
	if !rep.Down || !strings.Contains(rep.Note, "dun dund service restart") || len(rep.Rows) != 1 || rep.Rows[0].Root == "" {
		t.Fatalf("down report: %+v", rep)
	}
}

// The report carries the model stages: dund's when it reports them, else
// what the config resolves to; the text form names each off stage's key.
func TestRagProjectsStages(t *testing.T) {
	ws, _, _ := ragFixture(t)
	old := tesseractOn
	tesseractOn = func() bool { return true }
	t.Cleanup(func() { tesseractOn = old })
	ev := ragProjectsReply(context.Background(), ws, "").(*proto.ControlEvent)
	for _, want := range []string{"embed: ", "segment: off (rule-based)", "identity: off (no summaries)", "vision: tesseract",
		"segment off:", "set facets.segment in", "set facets.identity in"} {
		if !strings.Contains(ev.Message, want) {
			t.Errorf("text lacks %q:\n%s", want, ev.Message)
		}
	}
	if !strings.Contains(ev.Message, "(tesseract reads text in images)") {
		t.Errorf("the vision hint names the stand-in\n%s", ev.Message)
	}
}

type fakeDropper struct{ got []proto.RagDrop }

func (f *fakeDropper) Drop(_ context.Context, q proto.RagDrop) (*proto.RagDropped, error) {
	f.got = append(f.got, q)
	return &proto.RagDropped{Project: q.Project, Index: q.Index, Removed: true, Bytes: 4 << 20}, nil
}

// Sources are config: the op writes the user file or the project's, the
// report reads them back with the scope and the size the off index keeps.
func TestRagProjectsSources(t *testing.T) {
	ws, other, _ := ragFixture(t)
	ctx := context.Background()
	if msg := ragProjectsOp(ctx, ws, []string{"source", "docs", "off", "--project", "alpha"}); !strings.Contains(msg, "docs is off for alpha") || !strings.Contains(msg, "stays on disk until dropped") {
		t.Errorf("project off: %q", msg)
	}
	if mcpserver.SourceOn(ws, "docs") || !mcpserver.SourceOn(other, "docs") {
		t.Fatalf("docs off leaked: alpha %v beta %v", mcpserver.SourceOn(ws, "docs"), mcpserver.SourceOn(other, "docs"))
	}
	if msg := ragProjectsOp(ctx, ws, []string{"source", "memory", "off"}); !strings.Contains(msg, "DUN_MEMORY=0") {
		t.Errorf("memory off must say how it relates to DUN_MEMORY=0: %q", msg)
	}
	rep := ragProjectsReport(ws)
	src := map[string]proto.RagSourceRow{}
	for _, s := range rep.Rows[0].Sources {
		src[s.Name] = s
	}
	if d := src["docs"]; d.On || d.Scope != "project" || d.Bytes != 8<<20 {
		t.Errorf("docs row: %+v", d)
	}
	if m := src["memory"]; m.On || m.Scope != "global" {
		t.Errorf("memory row: %+v", m)
	}
	if c := src["code"]; !c.On || c.Scope != "default" || c.Bytes != 40<<20 {
		t.Errorf("code row: %+v", c)
	}
	if rep.SourcesGlobal["memory"] != false || len(rep.SourcesGlobal) != 1 {
		t.Errorf("global: %+v", rep.SourcesGlobal)
	}
	text := ragProjectsReply(ctx, ws, "").(*proto.ControlEvent).Message
	for _, want := range []string{"alpha: code on · docs off (8 MB kept) · sessions on · memory off (1 MB kept)", "drop <project> [source]"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	ragProjectsOp(ctx, ws, []string{"source", "docs", "unset", "--project", "alpha"})
	if !mcpserver.SourceOn(ws, "docs") {
		t.Error("unset must fall back to on")
	}
	for _, bad := range [][]string{{"source", "web", "off"}, {"source", "docs", "maybe"}, {"source", "docs", "off", "--project", "gamma"}} {
		msg := ragProjectsOp(ctx, ws, bad)
		if !strings.Contains(msg, "usage") && !strings.Contains(msg, "no directory") {
			t.Errorf("%v: %q", bad, msg)
		}
	}
}

// Drop deletes the index of a source that is off, says what it freed, and
// refuses one that is on.
func TestRagProjectsDrop(t *testing.T) {
	ws, _, _ := ragFixture(t)
	d := &fakeDropper{}
	old := ragDropFor
	ragDropFor = func() harness.RagDropper { return d }
	t.Cleanup(func() { ragDropFor = old })
	ctx := context.Background()
	if msg := ragProjectsOp(ctx, ws, []string{"drop", "alpha", "docs"}); !strings.Contains(msg, "switch it off first") || len(d.got) != 0 {
		t.Fatalf("on: %q %v", msg, d.got)
	}
	ragProjectsOp(ctx, ws, []string{"source", "docs", "off", "--project", "alpha"})
	ragProjectsOp(ctx, ws, []string{"source", "memory", "off", "--project", "alpha"})
	msg := ragProjectsOp(ctx, ws, []string{"drop", "alpha"})
	if len(d.got) != 3 || d.got[0].Index != "docs" || d.got[1].Index != "memories" || d.got[2].Index != "strategies" ||
		!strings.Contains(msg, "dropped docs, memory of alpha") || !strings.Contains(msg, "from scratch") {
		t.Errorf("drop all off: %v %q", d.got, msg)
	}
	d.got = nil
	if msg := ragProjectsOp(ctx, ws, []string{"drop", "beta"}); !strings.Contains(msg, "no source that is off") || len(d.got) != 0 {
		t.Errorf("nothing off: %q %v", msg, d.got)
	}
}
