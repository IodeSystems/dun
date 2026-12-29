package dund

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// lastArgs is the flags session id's latest engine was started with.
func lastArgs(sp *fakeSpawner, id string) []string {
	var out []string
	for _, a := range sp.spawnArgs() {
		if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == id {
			out = a
		}
	}
	return out
}

func refOf(t *testing.T, name string) string {
	t.Helper()
	s, err := sandbox.Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox.Ref(s)
}

// fakeProc points procRoot at a /proc where pid 100 runs for a session
// (DUN_SESSION_TOKEN), 200 is its child (a client from its shell) and 300
// is the person's own client.
func fakeProc(t *testing.T) {
	t.Helper()
	proc := t.TempDir()
	for pid, f := range map[string][2]string{
		"100": {"PATH=/bin\x00DUN_SESSION_TOKEN=tok\x00", "100 (bash) S 1 0"},
		"200": {"PATH=/bin\x00", "200 (dun) S 100 0"},
		"300": {"PATH=/bin\x00", "300 (dun) S 1 0"},
	} {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		_ = os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(f[0]), 0o600)
		_ = os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(f[1]), 0o600)
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
}

// grantSvc is a service with a root at --sandbox balanced and the spawn
// of an owner by it that asks spawn.
func grantSvc(t *testing.T, spawn proto.SpawnGrant) (*Service, *fakeSpawner, string, proto.PeerReply) {
	t.Helper()
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	root, err := svc.Create(alice, t.TempDir(), []string{"--sandbox", "balanced", "--data", "off", "--model", "m1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := svc.Get(alice, root)
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
		Text: ownerPlan, Folder: t.TempDir(), Until: "plan turns 20", Grant: spawn}})
	if rep.Error != "" {
		t.Fatalf("spawn: %+v", rep)
	}
	waitRecord(t, sp, "user "+rep.ID+": [dun] your plan: yours")
	return svc, sp, root, rep
}

// A child that asks a looser sandbox than its spawner's gets the
// spawner's, and the spawn's answer says so; one that asks a stricter one
// gets it.
func TestGrant_LooserSandboxGetsTheSpawners(t *testing.T) {
	svc, sp, root, rep := grantSvc(t, proto.SpawnGrant{Sandbox: "open"})
	args := lastArgs(sp, rep.ID)
	if i := slices.Index(args, "--sandbox"); i < 0 || args[i+1] != refOf(t, "balanced") {
		t.Fatalf("args %q: want the spawner's balanced", args)
	}
	if !strings.Contains(rep.Sent, "Its sandbox is balanced") || !strings.Contains(rep.Sent, "Clamped to the spawner's grant: sandbox open would widen balanced") {
		t.Fatalf("the answer: %q", rep.Sent)
	}
	// Its model and data policy are the spawner's (no model asked).
	for _, want := range [][]string{{"--model", "m1"}, {"--data", "off"}} {
		if i := slices.Index(args, want[0]); i < 0 || args[i+1] != want[1] {
			t.Fatalf("args %q: want %q", args, want)
		}
	}
	from, _ := svc.Get(alice, root)
	r2 := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
		Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Model: "m2", Grant: proto.SpawnGrant{Sandbox: "secure"}}})
	if r2.Error != "" || strings.Contains(r2.Sent, "Clamped") {
		t.Fatalf("a stricter one: %+v", r2)
	}
	waitRecord(t, sp, "user "+r2.ID+": [dun] your plan: yours")
	a2 := lastArgs(sp, r2.ID)
	if i := slices.Index(a2, "--sandbox"); i < 0 || a2[i+1] != refOf(t, "secure") {
		t.Fatalf("args %q: want secure", a2)
	}
	// Another model: zero retention, not the spawner's "off" (the person
	// confirmed m1 without it, not m2).
	if i := slices.Index(a2, "--data"); i < 0 || a2[i+1] != "zdr" || !slices.Contains(a2, "m2") {
		t.Fatalf("args %q: want --data zdr and m2", a2)
	}
}

// A spawner narrowed narrows its child at the child's next start: the
// child's flags are its grant clamped again against its spawner's now.
func TestGrant_ParentNarrowedNarrowsChildAtNextStart(t *testing.T) {
	svc, sp, root, rep := grantSvc(t, proto.SpawnGrant{})
	if err := svc.SwitchSandbox(alice, 0, root, "paranoid"); err != nil {
		t.Fatal(err)
	}
	if err := svc.RestartEngine(alice, rep.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		a := lastArgs(sp, rep.ID)
		i := slices.Index(a, "--sandbox")
		return i >= 0 && a[i+1] == refOf(t, "paranoid")
	})
}

// mcp_share of a server the session's grant does not name is refused,
// before any upstream starts.
func TestGrant_McpShareOfAnUngrantedServerIsRefused(t *testing.T) {
	svc, sp, _, rep := grantSvc(t, proto.SpawnGrant{MCP: []string{"docs"}})
	if a := lastArgs(sp, rep.ID); !slices.Contains(a, "--mcp-servers=docs") {
		t.Fatalf("args %q: want --mcp-servers=docs", a)
	}
	child, _ := svc.Get(alice, rep.ID)
	req, _ := json.Marshal(map[string]any{"spec": map[string]any{"id": "github", "command": "/bin/false"}})
	r := svc.peerOp(child, nil, proto.PeerRequest{Op: "mcp_share", Share: &proto.McpShareReq{Request: string(req)}})
	if !strings.Contains(r.Error, "server github is not in this session's grant (granted: docs)") {
		t.Fatalf("share: %+v", r)
	}
}

// A sandbox widened from inside a session is refused; narrowed from
// there, or widened by the person's own client, it goes.
func TestGrant_SwitchSandboxWideningIsThePersons(t *testing.T) {
	fakeProc(t)
	svc, _, root, _ := grantSvc(t, proto.SpawnGrant{})
	for _, pid := range []int{100, 200} {
		if err := svc.SwitchSandbox(alice, pid, root, "open"); !errors.Is(err, errWidenInSession) {
			t.Fatalf("pid %d widened: %v", pid, err)
		}
		if err := svc.restartWidens(alice, pid, root, []string{"--sandbox", "none"}); !errors.Is(err, errWidenInSession) {
			t.Fatalf("pid %d restart widened: %v", pid, err)
		}
	}
	if err := svc.SwitchSandbox(alice, 200, root, "secure"); err != nil {
		t.Fatalf("a narrowing from a session: %v", err)
	}
	if err := svc.SwitchSandbox(alice, 300, root, "open"); err != nil {
		t.Fatalf("the person's widening: %v", err)
	}
	rs, _ := svc.Get(alice, root)
	if g := svc.grantOf(rs); g.Sandbox != refOf(t, "open") {
		t.Fatalf("grant %+v", g)
	}
}

// A spawn is the person's only with the one-time ticket dund put on the
// person's /plan spawn to that engine (personTicket). No ticket, a made-up
// one, one from a client inside a session (none is given), or one used
// already: the session's own. A session's spawn sent while the person's
// was in flight does not take the person's ticket.
func TestGrant_PersonTicketIsBound(t *testing.T) {
	fakeProc(t)
	svc, _, root, _ := grantSvc(t, proto.SpawnGrant{})
	from, _ := svc.Get(alice, root)
	spawn := func(ticket string) string {
		r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
			Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Ticket: ticket}})
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		return summaryOf(t, svc, r.ID).SpawnedBy
	}
	if by := spawn(""); by != root {
		t.Fatalf("no ticket: spawned by %q, want %q", by, root)
	}
	if by := spawn("made-up"); by != root {
		t.Fatalf("a made-up ticket: spawned by %q", by)
	}
	if tk := ticketOf(from.personTicket(200, personSpawnCmd)); tk != "" { // a client in the session's shell
		t.Fatalf("from inside a session: ticket %q", tk)
	}
	tk := ticketOf(from.personTicket(300, personSpawnCmd)) // the person's TUI
	if tk == "" {
		t.Fatal("the person's /plan spawn got no ticket")
	}
	// The session's own spawn while the person's is in flight.
	if by := spawn(""); by != root {
		t.Fatalf("the concurrent session spawn: spawned by %q", by)
	}
	if by := spawn(tk); by != proto.PlanOwnerOf {
		t.Fatalf("the person's: spawned by %q", by)
	}
	if by := spawn(tk); by != root {
		t.Fatalf("one ticket, one spawn: spawned by %q", by)
	}
	// A ticket is this engine's: another session's engine cannot use it.
	other, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	oses, _ := svc.Get(alice, other)
	tk2 := ticketOf(from.personTicket(300, personSpawnCmd))
	r := svc.peerOp(oses, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Ticket: tk2}})
	if r.Error != "" || summaryOf(t, svc, r.ID).SpawnedBy != other {
		t.Fatalf("another engine's use: %+v", r)
	}
}

// For one release the registry's args carry the child's confinement as
// flags an older dund knows (never --mcp-servers or --no-spawn): an older
// dund, which reads no grant, starts it at the same sandbox and data
// policy. A record without a grant (an older dund's) starts the same here.
func TestGrant_OlderDundStartsTheChildTheSameWay(t *testing.T) {
	svc, _, _, rep := grantSvc(t, proto.SpawnGrant{Sandbox: "secure", NoSpawn: true})
	dir := svc.dir
	svc.Close()
	b, err := os.ReadFile(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recs []map[string]any
	if err := json.Unmarshal(b, &recs); err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, r := range recs {
		if r["id"] != rep.ID {
			continue
		}
		for _, a := range r["args"].([]any) {
			args = append(args, a.(string))
		}
		if r["grant"] == nil {
			t.Fatalf("no grant recorded: %v", r)
		}
		delete(r, "grant") // as an older dund writes it back
	}
	for _, want := range [][]string{{"--sandbox", refOf(t, "secure")}, {"--data", "off"}, {"--model", "m1"}} {
		if i := slices.Index(args, want[0]); i < 0 || args[i+1] != want[1] {
			t.Fatalf("recorded args %q: want %q", args, want)
		}
	}
	if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, grant.FlagMCP) || a == grant.FlagNoSpawn }) {
		t.Fatalf("recorded args %q carry a flag an older engine refuses", args)
	}
	if err := checkArgs(args); err != nil {
		t.Fatalf("recorded args: %v", err)
	}
	b, _ = json.Marshal(recs)
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	sp2 := &fakeSpawner{}
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if err := svc2.RestartEngine(alice, rep.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return lastArgs(sp2, rep.ID) != nil })
	a := lastArgs(sp2, rep.ID)
	if i := slices.Index(a, "--sandbox"); i < 0 || a[i+1] != refOf(t, "secure") {
		t.Fatalf("started at %q: want secure", a)
	}
}

// A session whose grant withholds the spawn right is refused by dund,
// whatever its engine does.
func TestGrant_NoSpawnIsRefused(t *testing.T) {
	svc, sp, _, rep := grantSvc(t, proto.SpawnGrant{NoSpawn: true})
	if a := lastArgs(sp, rep.ID); !slices.Contains(a, grant.FlagNoSpawn) {
		t.Fatalf("args %q: want --no-spawn", a)
	}
	child, _ := svc.Get(alice, rep.ID)
	r := svc.peerOp(child, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan"}})
	if !strings.Contains(r.Error, "may not start sessions") {
		t.Fatalf("spawn: %+v", r)
	}
}
