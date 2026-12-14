package dunagent

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// The composition test for sp_1m9tjy7fr8ss7kkytmp254: an in-process dund
// and the agent's pair path. The agent joins the engine as a paired host
// — recorded there by name and by its key's fingerprint, and keeping it in
// its own peers.json — and a stranger that never has the code typed does
// not join.
func TestDunAgentJoinsEngineAsPairedHost(t *testing.T) {
	// The engine's dund: its peer manager on a real /peer listener.
	dundDir := t.TempDir()
	os.Chmod(dundDir, 0o700)
	if err := dundpeer.WriteName(dundDir, "engine"); err != nil {
		t.Fatal(err)
	}
	dm, err := dundpeer.Open(dundpeer.Config{Dir: dundDir, Build: "test",
		Backoff: func(int) time.Duration { return 20 * time.Millisecond }, PingEvery: time.Second, PollEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	dm.Start()
	defer dm.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/peer", dm)
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()
	addr := ln.Addr().String()

	// The agent, as the person runs it: pair, then keep the link.
	agentDir := t.TempDir()
	os.Chmod(agentDir, 0o700)
	var out bytes.Buffer
	codes := make(chan dundpeer.Code, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{Dir: agentDir, Name: "workbench", DundAddr: addr, Build: "dun-agent/test",
			Out: &out, OnCode: func(cd dundpeer.Code) { codes <- cd },
			Backoff: func(int) time.Duration { return 20 * time.Millisecond }, PingEvery: time.Second, PollEvery: time.Hour, Linger: 3 * time.Second})
	}()

	// The person on the engine host, as `dun dund pair` does: type the code
	// the agent shows. Not inside OnCode: Approve waits for the handshake.
	var cd dundpeer.Code
	select {
	case cd = <-codes:
	case <-time.After(10 * time.Second):
		t.Fatalf("the agent never showed a pairing code:\n%s", out.String())
	}
	rec, err := dm.Approve(cd.Code)
	if err != nil {
		t.Fatalf("pairing on the engine: %v", err)
	}

	// The paired machine appears as a host: by name, by fingerprint, with
	// its build saying what it is, and connected.
	eventually(t, "the host to be linked", func() bool {
		for _, p := range dm.Peers() {
			if p.Name == rec.Name {
				return p.State == dundpeer.StateConnected
			}
		}
		return false
	})
	var found dundpeer.Status
	for _, p := range dm.Peers() {
		if p.Name == rec.Name {
			found = p
		}
	}
	id, err := dundpeer.LoadIdentity(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if want := dundpeer.Fingerprint(id.Pub()); found.Fingerprint != want {
		t.Errorf("the host is recorded as key %s, want %s (the agent's own key)", found.Fingerprint, want)
	}
	if found.Build != "dun-agent/test" {
		t.Errorf("the host's build is %q, want dun-agent/test (what says it is a host)", found.Build)
	}
	if rec.Name != "workbench" {
		t.Errorf("the engine recorded the host as %q, want workbench", rec.Name)
	}
	// And the agent keeps its side of the record: the dund it paired with,
	// by name and fingerprint, in its own peers.json.
	aps, err := dundpeer.LoadPeers(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(aps) != 1 || aps[0].Name != "engine" || dundpeer.Fingerprint(aps[0].PubKey()) != dm.Fingerprint() {
		t.Errorf("the agent's peers.json is %+v, want the one dund %s (key %s)", aps, "engine", dm.Fingerprint())
	}

	// A stranger without the code does not join: it dials, shows a code of
	// its own that nobody types, and is refused when its wait ends.
	strangerDir := t.TempDir()
	os.Chmod(strangerDir, 0o700)
	sctx, scancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer scancel()
	if err := Run(sctx, Config{Dir: strangerDir, Name: "stranger", DundAddr: addr, Build: "dun-agent/test",
		Backoff: func(int) time.Duration { return 20 * time.Millisecond }, PingEvery: time.Second, PollEvery: time.Hour}); err == nil {
		t.Fatal("the stranger paired without the code being typed")
	}
	for _, p := range dm.Peers() {
		if p.Name == "stranger" {
			t.Errorf("the stranger joined the engine without a code: %+v", p)
		}
	}

	// The agent stops when its context is done, and says so.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run after the pairing: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop when its context was done")
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
