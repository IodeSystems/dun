package acpgw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// modelRow is the gateway source's row for id, nil when there is none.
func modelRow(s *Server, id string) *proto.ModelSession {
	in := s.modelSource(context.Background())
	for i := range in.Sessions {
		if in.Sessions[i].ID == id {
			return &in.Sessions[i]
		}
	}
	return nil
}

// A stream a session starts with dun_subproject is that session's child
// (docs/notes/stream-children.md, phase a): the gateway writes who started
// it on the new session's log header and on the subproject's projects.json
// entry, and its model row says so, so the host's model puts it under the
// starter's ask. The person's own New subproject names nobody.
func TestSubprojectRecordsItsStarter(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})
	d := dial(t, hs)
	d.init()
	starter := d.newSessionIn(work)
	ctx := context.Background()

	out, _ := s.projectTool(ctx, mcpBinding{agent: "fake", sid: starter}, "dun_subproject", json.RawMessage(`{"prompt":"echo from the ask","slug":"stream"}`))
	m := regexp.MustCompile(`id ([^)]+)\)`).FindStringSubmatch(toolTextOf(out))
	if m == nil {
		t.Fatalf("dun_subproject: %s", toolTextOf(out))
	}
	child := m[1]
	path := filepath.Join(work, "stream")

	// projects.json: the entry names its starter.
	f := s.projects.load()
	if e := f.find(path); e == nil || e.StartedBy != "fake:"+starter {
		t.Fatalf("projects.json entry: %+v", e)
	}
	// The log's header names it, once the session's log is written.
	a := s.agents["fake"]
	logPath := a.logs.path(child)
	testwait.Until(t, "the child's log header", 0, func() bool {
		h, ok := readLogHeader(logPath)
		return ok && h.SpawnedBy == "fake:"+starter
	})
	// The model: the child's row is spawned by the starter's model id; the
	// starter's own row by nobody.
	if r := modelRow(s, "fake:"+child); r == nil || r.SpawnedBy != "fake:"+starter {
		t.Fatalf("the child's model row: %+v", r)
	}
	if r := modelRow(s, "fake:"+starter); r == nil || r.SpawnedBy != "" {
		t.Fatalf("the starter's model row: %+v", r)
	}
	// And the host's model nests it under the starter's ask: one ask, two
	// chats, the child's parent the starter, spawned.
	recs := hostmodel.Derive(map[string]proto.ModelInput{"gateway": s.modelSource(ctx)}, hostmodel.Options{})
	var asks []string
	var childChat *proto.Chat
	for _, r := range recs {
		if r.Type != proto.RecChat {
			continue
		}
		c, _ := r.Chat()
		if c.Ask != nil {
			asks = append(asks, r.ID)
		}
		if r.ID == "fake:"+child {
			childChat = c
		}
	}
	if childChat == nil || childChat.Parent == nil || childChat.Parent.ID != "fake:"+starter || !childChat.Spawned || childChat.Ask != nil {
		t.Fatalf("the child's chat: %+v", childChat)
	}
	for _, id := range asks {
		if id == "fake:"+child {
			t.Fatalf("the child is an ask of its own: %v", asks)
		}
	}

	// Hand-off: a log written afresh (a session/load's replay, a rewrite
	// after a restart) keeps it, though the session in memory lost it.
	a.mu.Lock()
	x := a.sessions[child]
	x.startedBy = ""
	a.startLog(x)
	kept := x.startedBy
	a.mu.Unlock()
	if h, _ := readLogHeader(logPath); h.SpawnedBy != "fake:"+starter || kept != "fake:"+starter {
		t.Fatalf("rewritten: header %q, session %q", h.SpawnedBy, kept)
	}

	// The person's New subproject: no starter, though a body tries to name one.
	code, b := projectCall(t, hs, "POST", "/projects/new", map[string]any{"parent": work, "prompt": "echo mine", "slug": "mine", "From": "fake:" + starter, "from": "fake:" + starter})
	if code != 200 {
		t.Fatalf("new: %d %s", code, b)
	}
	var mine subprojectRes
	_ = json.Unmarshal(b, &mine)
	f = s.projects.load()
	if e := f.find(mine.Path); e == nil || e.StartedBy != "" {
		t.Fatalf("the person's subproject names a starter: %+v", e)
	}
	testwait.Until(t, "the person's subproject's log", 0, func() bool {
		_, ok := readLogHeader(a.logs.path(mine.SessionID))
		return ok
	})
	if h, _ := readLogHeader(a.logs.path(mine.SessionID)); h.SpawnedBy != "" {
		t.Fatalf("the person's subproject's header: %q", h.SpawnedBy)
	}
	if r := modelRow(s, "fake:"+mine.SessionID); r == nil || r.SpawnedBy != "" {
		t.Fatalf("the person's subproject's row: %+v", r)
	}
}

// New beside old: a log from before (no spawnedBy) reads as it did, a
// root; a header naming a starter the host does not know leaves the
// session a root too, never in no ask at all; and a gateway from before
// (its header struct without the field) reads the new header as it read
// any. Rolling back is that last case: nothing to migrate.
func TestStarterOldAndUnknown(t *testing.T) {
	s, _, _ := projectsServer(t)
	dir := filepath.Join(s.Home, "logs", "fake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(id, hdr string) {
		body := hdr + "\n" + `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + id + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"}}}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("old1", `{"dunacpLog":1,"sessionId":"old1","cwd":"/w"}`)
	write("lost1", `{"dunacpLog":1,"sessionId":"lost1","cwd":"/w","spawnedBy":"fake:gone"}`)
	write("kid1", `{"dunacpLog":1,"sessionId":"kid1","cwd":"/w/sub","spawnedBy":"fake:old1"}`)
	if r := modelRow(s, "fake:old1"); r == nil || r.SpawnedBy != "" {
		t.Fatalf("an old log: %+v", r)
	}
	if r := modelRow(s, "fake:lost1"); r == nil || r.SpawnedBy != "" {
		t.Fatalf("an unknown starter: %+v", r)
	}
	if r := modelRow(s, "fake:kid1"); r == nil || r.SpawnedBy != "fake:old1" {
		t.Fatalf("a known starter: %+v", r)
	}
	// A reader from before: the header's other fields, the new one ignored.
	b, _ := os.ReadFile(filepath.Join(dir, "kid1.jsonl"))
	var before struct {
		Version   int    `json:"dunacpLog"`
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	if err := json.Unmarshal([]byte(strings.SplitN(string(b), "\n", 2)[0]), &before); err != nil || before.SessionID != "kid1" || before.Cwd != "/w/sub" {
		t.Fatalf("an older reader: %+v %v", before, err)
	}
}

// A gateway whose dun is found by detection alone (no agents.json names
// it, as the installer leaves the managed dun): its model source's first
// read knows that agent before it reads the logs, so the first put, at the
// gateway's start, has the stream's starter. Read the other way round, the
// first put had none of the logs, and nothing put again until a log
// changed (the streams fixture's first trial: the stream an ask of its own).
func TestModelSourceDetectsBeforeItReadsTheLogs(t *testing.T) {
	t.Parallel()
	uh := t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	fakeBin(t, bin, "dun", fakeDunEnv("v0.26.0", filepath.Join(t.TempDir(), "starts")))
	d := testDetector(t, t.TempDir(), uh, bin)
	rows := d.Detect(context.Background(), Config{}, LookAnswer)
	if len(rows) != 1 || !rows[0].OK() {
		t.Fatalf("detection: %+v", rows)
	}
	id := rows[0].ID

	s := NewServer(Config{}, "tok", t.Logf)
	t.Cleanup(s.Close)
	s.Home = t.TempDir()
	s.mcpx.dund, s.mcpx.dunServers = nil, nil
	s.dmu.Lock()
	s.det = &detection{d: d, stamp: "before"} // stale: the first look detects
	s.dmu.Unlock()
	if n := len(s.agentList()); n != 0 {
		t.Fatalf("%d agents before detection", n)
	}
	dir := filepath.Join(s.Home, "logs", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(sid string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"}}}}` + "\n"
	}
	_ = os.WriteFile(filepath.Join(dir, "ask1.jsonl"), []byte(`{"dunacpLog":1,"sessionId":"ask1","cwd":"/w"}`+"\n"+line("ask1")), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "kid1.jsonl"), []byte(`{"dunacpLog":1,"sessionId":"kid1","cwd":"/w/sub","spawnedBy":"`+id+`:ask1"}`+"\n"+line("kid1")), 0o600)

	in := s.modelSource(context.Background())
	got := map[string]string{}
	for _, r := range in.Sessions {
		got[r.ID] = r.SpawnedBy
	}
	if by, ok := got["kid1"]; !ok || by != "ask1" {
		t.Fatalf("the first read: %+v", in.Sessions)
	}
}
