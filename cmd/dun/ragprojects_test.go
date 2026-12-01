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
				{Project: "alpha", State: "open", Files: 3120, Bytes: 48 << 20, LastIndex: now.Add(-2 * time.Minute)},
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
