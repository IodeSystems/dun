package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The startup budget, pinned with no clock (docs/decisions.md, "Startup:
// instant, and every phase timed"): an engine names its session before its
// slow phases, so dund's create (and an editor's session/new behind it)
// does not wait on them. The provider's /props is held on a channel: the
// session event comes while it is held, a phases event names the phase
// that waits on it, and once it is let go the ledger names every phase.
func TestEngine_NamesItsSessionBeforeTheSlowPhases(t *testing.T) {
	t.Parallel() // runs the built dun (testDun): its own process and env
	release := make(chan struct{})
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	defer let()
	asked := make(chan string, 16)
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "props") || strings.HasSuffix(r.URL.Path, "/models") {
			select {
			case asked <- r.URL.Path:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	defer let() // before the server's Close, which waits for the held requests

	home := t.TempDir()
	cmd := exec.Command(testDun(t), "--engine", "--no-suggest")
	cmd.Dir = t.TempDir()
	cmd.Env = append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1", "POLY_LSP_NO_DAEMON=1",
		"DUN_URL="+llm.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		let()
		stdin.Close()
		_ = cmd.Process.Kill() // this test's own engine, by its handle
		_ = cmd.Wait()
	}()
	events := make(chan proto.Event, 256)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(what string, match func(proto.Event) bool) proto.Event {
		t.Helper()
		for {
			ev, ok := <-events
			if !ok {
				t.Fatalf("the engine ended before %s", what)
			}
			if match(ev) {
				return ev
			}
		}
	}

	// The provider is asked, and held; the session is named meanwhile.
	testwait.Recv(t, "the provider's /props asked", 0, asked)
	sess := next("the session event", func(ev proto.Event) bool { _, ok := ev.Payload.(*proto.Session); return ok })
	if sess.Payload.(*proto.Session).ID == "" {
		t.Fatal("a session event with no id")
	}
	// What runs now is said: the phase waiting on the provider.
	next("a phases event naming the phase held on the provider", func(ev proto.Event) bool {
		p, ok := ev.Payload.(*proto.Phases)
		return ok && p.Scope == proto.PhasesStartup && p.Running == "model's context window"
	})
	let()
	done := next("the startup ledger's end", func(ev proto.Event) bool {
		p, ok := ev.Payload.(*proto.Phases)
		return ok && p.Scope == proto.PhasesStartup && p.Done
	}).Payload.(*proto.Phases)
	var names []string
	for _, p := range done.Timing.Phases {
		names = append(names, p.Name)
	}
	for _, want := range []string{"process start and package init", "flags and config", "session file and profile",
		"worktree", "config", "session", "built-in servers", "model's context window", "reasoning replay", "tools",
		"sub-agents", "session history and totals"} {
		if !slices.Contains(names, want) {
			t.Errorf("the startup ledger %v lacks %q", names, want)
		}
	}
	ready := next("ready", func(ev proto.Event) bool { _, ok := ev.Payload.(*proto.Ready); return ok }).Payload.(*proto.Ready)
	if ready.Startup == nil || len(ready.Startup.Phases) != len(done.Timing.Phases) {
		t.Errorf("ready's startup %+v is not the ledger's", ready.Startup)
	}
	// The ledger is kept beside the session.
	files, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*.timings.jsonl"))
	if len(files) == 0 {
		t.Errorf("no timings file under %s", home)
	} else if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), `"scope":"startup"`) {
		t.Errorf("the timings file holds no startup ledger: %s", b)
	}
}
