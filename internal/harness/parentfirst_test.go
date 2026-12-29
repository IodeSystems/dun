package harness

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// ownerAskLink is dund's side for a plan owner: a real ask store
// (proposeLink), each ask addressed to spawner as dund's planAsk does (""
// the person).
type ownerAskLink struct {
	proposeLink
	spawner string
}

func (l *ownerAskLink) SpawnOwner(context.Context, PlanSpawnRequest) (PlanSpawned, error) {
	return PlanSpawned{}, nil
}

func (l *ownerAskLink) ReportOwner(context.Context, string) (string, error) { return l.spawner, nil }

func (l *ownerAskLink) Ask(ctx context.Context, a proto.StepAsk) (proto.StepAsk, error) {
	if l.spawner != "" && a.Revises == "" {
		a.To = l.spawner
	}
	got, err := l.proposeLink.Ask(ctx, a)
	if got.To != "" {
		got.ToName = "dun:110000"
	}
	return got, err
}

func (l *ownerAskLink) AskRecord(context.Context) (proto.AskRecord, error) {
	rec := l.asks.Record("s1")
	for i := range rec.Open {
		if rec.Open[i].To != "" {
			rec.Open[i].ToName = "dun:110000"
		}
	}
	return rec, nil
}

func ownerAskHarness(t *testing.T, spawner string) (*Harness, *ownerAskLink) {
	t.Helper()
	link := &ownerAskLink{proposeLink: proposeLink{asks: plansvc.OpenAsks(plansvc.DirState(t.TempDir()), "")}, spawner: spawner}
	h, _ := harness(t, func(c *Config) {
		c.Peers, c.NoPlanAdvance, c.Outbox, c.NonInteractive = link, true, true, false
		c.Ask = func(context.Context, string, []string, bool, bool, []string) (string, error) { return "SQLite", nil }
	})
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner(""); err != nil {
		t.Fatal(err)
	}
	return h, link
}

// A plan owner a session spawned asks as any session does: dund keeps the
// ask, addressed to the spawner, and the owner is told it went there, not
// to the person, by its id.
func TestOwnerFirst_AskGoesToTheSpawner(t *testing.T) {
	parallel(t)
	h, link := ownerAskHarness(t, "20261228-100000")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --option SQLite --pros small --cons few --risks none --option Postgres --pros big --cons ops --risks none --recommend SQLite --tldr "the db" --why "small" --file go.mod`})
	all := link.asks.All()
	if len(all) != 1 || all[0].To != "20261228-100000" {
		t.Fatalf("kept: %+v (%q)", all, out)
	}
	if !strings.Contains(out, "sent to dun:110000, which spawned you, not to the person (ask:"+all[0].ID+")") || !strings.Contains(out, "blocked by dun:110000") {
		t.Fatalf("the owner's answer: %q", out)
	}
	// The step is blocked by who has the ask: the spawner, by name.
	blockedBy := func() (string, string) {
		t.Helper()
		n := h.currentPlan().Get(all[0].Step)
		if n == nil {
			t.Fatalf("no step %s", all[0].Step)
		}
		return planfile.BlockedBy(n), n.Why
	}
	if by, why := blockedBy(); by != "dun:110000" || why != "waiting on dun:110000's answer" {
		t.Fatalf("blocked by %q (%q)", by, why)
	}
	// Forwarded to the person (dund readdresses it, and sends plan-block):
	// the step is blocked by the person again, as the record says, whatever
	// the control's By.
	if _, ok := link.asks.Readdress(all[0].ID, "", "", "forwarded by dun:110000: theirs"); !ok {
		t.Fatal("not open")
	}
	if got := h.PlanBlockCmd(`{"step":"` + all[0].Step + `","by":"dun:stale"}`); !strings.Contains(got, "blocked by you") {
		t.Fatalf("plan-block: %q", got)
	}
	if by, why := blockedBy(); by != "you" || why != planfile.AskNodeWhy {
		t.Fatalf("after the forward: blocked by %q (%q)", by, why)
	}
}

// A plan owner's proposal waits on its spawner; the owner blocks what
// needs it and goes on (one wording with the owner's prompt).
func TestOwnerFirst_ProposalGoesToTheSpawner(t *testing.T) {
	parallel(t)
	h, link := ownerAskHarness(t, "20261228-100000")
	got, msg := proposeCall(t, h, h.control.token, map[string]any{"name": "note", "text": "0.5 is out", "use": "post to #announce",
		"why": "deployed", "tldr": "the note", "risks": "none"})
	if msg != "" || !strings.Contains(got, "Sent to dun:110000, not to the person") || !strings.Contains(got, "Block the steps that need it and go on") {
		t.Fatalf("propose: %q %q", got, msg)
	}
	if all := link.asks.All(); len(all) != 1 || all[0].To != "20261228-100000" || len(all[0].Artifacts) != 1 {
		t.Fatalf("kept: %+v", all)
	}
}

// The person spawned it: its ask waits on the person, as a root's does.
func TestOwnerFirst_PersonSpawnedAsksThePerson(t *testing.T) {
	parallel(t)
	h, link := ownerAskHarness(t, "")
	got, msg := proposeCall(t, h, h.control.token, map[string]any{"name": "note", "text": "hi", "use": "post", "why": "w", "tldr": "t", "risks": "none"})
	if msg != "" || !strings.Contains(got, "The person approves or rejects it") {
		t.Fatalf("propose: %q %q", got, msg)
	}
	if all := link.asks.All(); len(all) != 1 || all[0].To != "" {
		t.Fatalf("kept: %+v", all)
	}
}

// A plan file's ask: from a session-spawned owner is the same record. The
// step cannot close while it waits on the spawner: the record says so,
// whatever the step's body says, in any order. Answered, it closes.
func TestOwnerFirst_PlanFileAskWaitsOnTheRecord(t *testing.T) {
	parallel(t)
	h, link := ownerAskHarness(t, "20261228-100000")
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "account.md"), []byte("Built and published.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	note, err := askOn(t, h, "2", "Is this done?", "doc: account.md")
	all := link.asks.All()
	if err != nil || len(all) != 1 || !strings.Contains(note, "step 2's ask went to dun:110000, which spawned you, not to the person (ask:"+all[0].ID+")") {
		t.Fatalf("the save: %q %v %+v", note, err, all)
	}
	closeAll := func(body string) string {
		t.Helper()
		b, err := os.ReadFile(h.planPath())
		if err != nil {
			t.Fatal(err)
		}
		text := regexp.MustCompile(`(?m)^## (\d) \[.\] (.*)$`).ReplaceAllString(string(b), "## $1 [x] $2\naccount: built")
		if body != "" {
			text = strings.TrimRight(text, "\n") + "\n\n" + body + "\n"
		}
		if err := h.planWrite(text); err != nil {
			t.Fatal(err)
		}
		return h.takeMoveNote()
	}
	if note := closeAll(""); !strings.Contains(note, "step 2 stays") || !strings.Contains(note, "(ask:"+all[0].ID+") waits on dun:110000") {
		t.Fatalf("the close: %q", note)
	}
	// A reordered body (a note moved past the ask's lines) changes nothing:
	// state is the record's.
	if note := closeAll("Done, says me."); !strings.Contains(note, "step 2 stays") {
		t.Fatalf("a reordered body closed it: %q", note)
	}
	if _, ok := link.asks.Take("alice", all[0].ID); !ok { // answered: dund's Take
		t.Fatal("not open")
	}
	if note := closeAll(""); strings.Contains(note, "step 2 stays") {
		t.Fatalf("answered, still open: %q", note)
	}
}

// A sidecar written before the registry was the one spawner record has
// "by" and "by_name": it still makes the session an owner, and its next
// write leaves them out.
func TestOwnerFirst_OldSidecarLoads(t *testing.T) {
	parallel(t)
	h, _ := ownerAskHarness(t, "20261216-110000")
	f := planOwnerFile(h.cfg.SessionFile)
	if err := os.WriteFile(f, []byte(`{"by":"20261201-000000","by_name":"old","task":"1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.owner.mu.Lock()
	h.owner.loaded = false // read again, as a resumed engine reads it
	h.owner.mu.Unlock()
	if !h.planOwned() || !strings.Contains(h.ownerSection(), "# You own the step handed to you, step 1") {
		t.Fatalf("not an owner: %q", h.ownerSection())
	}
	if err := h.SetPlanOwner("1"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	if strings.Contains(string(b), `"by"`) || strings.Contains(string(b), "by_name") || !strings.Contains(string(b), `"task": "1"`) {
		t.Fatalf("sidecar: %s", b)
	}
}
