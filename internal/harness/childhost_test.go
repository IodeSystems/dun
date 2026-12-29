package harness

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"

	"github.com/iodesystems/dun/proto"
)

// A sub-agent is a hosted session (childid.go; docs/sessions.md "Sub-agents
// are sessions"): its id is <parent>.<n>, its host is told its turns, and
// its life follows its parent's session.

// fakeHost records what a ChildHost is told.
type fakeHost struct {
	mu     sync.Mutex
	wired  []string
	began  []string     // "<id> <text>"
	ended  []string     // "<id> <reply>"
	queued []string     // "<id> <msgID> <text>"
	spend  []ChildSpend // aligned with ended
	briefs []string     // "<id> <text>"
}

func (f *fakeHost) Wire(id string, _ *Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wired = append(f.wired, id)
}

func (f *fakeHost) TurnBegan(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.began = append(f.began, id+" "+text)
}

func (f *fakeHost) TurnEnded(id string, _ *Harness, res agent.TurnResult, err error, spend ChildSpend) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, id+" "+res.Reply)
	f.spend = append(f.spend, spend)
}

func (f *fakeHost) spends() []ChildSpend {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ChildSpend(nil), f.spend...)
}

func (f *fakeHost) QueuedEcho(id, msgID, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queued = append(f.queued, id+" "+msgID+" "+text)
}

func (f *fakeHost) Brief(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.briefs = append(f.briefs, id+" "+text)
}

func (f *fakeHost) briefsSaid() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.briefs...)
}

func (f *fakeHost) queuedEchoes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queued...)
}

func (f *fakeHost) snapshot() (wired, began, ended []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.wired...), append([]string(nil), f.began...), append([]string(nil), f.ended...)
}

func startHosted(t *testing.T, ws, sessionFile string, runners map[string]*scriptRunner, host ChildHost) *Harness {
	t.Helper()
	var mu sync.Mutex
	h, err := Start(context.Background(), Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: &scriptRunner{}, Exec: &HostShell{Dir: ws},
		ClientFor: func(_, model string) (ChildClient, error) {
			mu.Lock()
			defer mu.Unlock()
			return ChildClient{Runner: runners[model]}, nil
		},
		SessionFile: sessionFile, Host: host,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestChildID_Address(t *testing.T) {
	if got := proto.ChildSession("20261217-010203", 5); got != "20261217-010203.5" {
		t.Errorf("ChildSessionID = %q", got)
	}
	for _, c := range []struct {
		id     string
		parent string
		n      int
		ok     bool
	}{
		{"20261217-010203.5", "20261217-010203", 5, true},
		{"20261217-010203-2.12", "20261217-010203-2", 12, true},
		{"20261217-010203", "", 0, false},
		{"20261217-010203.0", "", 0, false},    // children count from 1
		{"a.1.2", "", 0, false},                // one level
		{"dun#3.5", "", 0, false},              // an address, not a session id (proto.ParseAddress)
		{"20261217-010203#5", "", 0, false},    // the old alias is the address parser's
		{"20261217-010203.sub5", "", 0, false}, // the file's name, not the id
	} {
		p, n, ok := proto.ParseChildSession(c.id)
		if p != c.parent || n != c.n || ok != c.ok {
			t.Errorf("proto.ParseChildSession(%q) = %q %d %v, want %q %d %v", c.id, p, n, ok, c.parent, c.n, c.ok)
		}
	}
	// A child's transcript is the file children have always had.
	if got := filepath.Base(SessionFile(t.TempDir(), "s.3")); got != "s.sub3.jsonl" {
		t.Errorf("SessionFile(s.3) = %q, want s.sub3.jsonl", got)
	}
}

// costedRound is a model round that replies with text and reports a cost.
func costedRound(text string, amount float64, currency string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{Cost: llm.Cost{Amount: amount, Currency: currency, Reported: true}}}
	}
}

// A sub-agent's spawn is refused with the way on: a sub-plan.
func TestChildHost_SpawnRefusedSaysSubPlan(t *testing.T) {
	if r := depthRefusal(); !strings.Contains(r, "does not launch sub-agents") || !strings.Contains(r, "Write a sub-plan instead") {
		t.Errorf("refusal: %s", r)
	}
}
