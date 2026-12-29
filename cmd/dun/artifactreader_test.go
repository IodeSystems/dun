package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The person's /artifact chat asks dund for the chat's session
// (plan_spawn). Until 2026-12-29 it did so on the input reader, the only
// reader of dund's replies: the engine answered nothing for the call's 2
// minutes, and the chat's report behind it never arrived. Now the command
// runs off the reader: the next control is answered while dund has not
// replied, the reply is read, and the chat's report reaches the engine.
func TestEngine_ArtifactChatControlLeavesTheReaderFree(t *testing.T) {
	t.Parallel()                                      // runs dun (testDun): its own process and env
	llm := httptest.NewServer(http.NotFoundHandler()) // no turn: the controls are the test
	defer llm.Close()
	home, ws := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "notes.md"), []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testDun(t), "--engine", "--no-suggest")
	cmd.Dir = ws
	cmd.Env = append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
		"DUN_URL="+llm.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=1")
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
	write := func(line string) {
		t.Helper()
		if _, err := io.WriteString(stdin, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	// next waits for the first event match takes; the test is dund, and
	// answers no other request.
	next := func(what string, match func(any) bool) {
		t.Helper()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatalf("the engine ended before %s", what)
				}
				if match(ev.Payload) {
					return
				}
			case <-testwait.After(t):
				t.Fatalf("no %s", what)
			}
		}
	}
	next("ready", func(p any) bool { _, ok := p.(*proto.Ready); return ok })
	// A control answered: the handler is installed, and the next control
	// runs on the reader, not in the start's replay of early ones.
	write(`{"type":"control","id":"acp","action":""}`)
	next("the first acp answer", func(p any) bool { c, ok := p.(*proto.ControlEvent); return ok && c.ID == "acp" })
	write(`{"type":"control","id":"artifact","action":"chat notes.md please summarise"}`)
	var rid string
	next("plan_spawn", func(p any) bool {
		r, ok := p.(*proto.PeerRequest)
		if ok && r.Op == "plan_spawn" {
			rid = r.RID
		}
		return rid != ""
	})
	// dund has not replied: the reader takes the next control at once.
	write(`{"type":"control","id":"acp","action":""}`)
	next("the acp answer", func(p any) bool { c, ok := p.(*proto.ControlEvent); return ok && c.ID == "acp" })
	rep, _ := json.Marshal(proto.PeerReply{RID: rid, ID: "20261229-000001", Name: "notes-chat", Started: true})
	write(`{"type":"peer_reply",` + strings.TrimPrefix(string(rep), "{"))
	next("the artifact answer", func(p any) bool {
		c, ok := p.(*proto.ControlEvent)
		if ok && c.ID == "artifact" && !strings.Contains(c.Message, "20261229-000001") {
			t.Fatalf("artifact answer %q, want the chat's session", c.Message)
		}
		return ok && c.ID == "artifact"
	})
	// The chat's report, as dund delivers it to its spawner.
	msg, _ := json.Marshal(proto.PeerMsg{From: "20261229-000001", FromName: "notes-chat", Text: "notes-chat finished: a summary"})
	write(`{"type":"peer",` + strings.TrimPrefix(string(msg), "{"))
	next("the report", func(p any) bool {
		n, ok := p.(*proto.Notification)
		return ok && n.Kind == "peer" && strings.Contains(n.Text, "a summary")
	})
}

// A dund call made on the input reader is refused at once, never waited on:
// its reply would come in on the reader it blocks (onreader.go).
func TestPeerLink_CallOnTheReaderIsRefused(t *testing.T) {
	p := newPeerLink(&emitter{w: io.Discard})
	done := make(chan error, 1)
	go func() {
		defer markReader()()
		_, err := p.callFor(context.Background(), proto.PeerRequest{Op: "plan_spawn"}, spawnTimeout)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "input reader") {
			t.Fatalf("err %v, want the refusal", err)
		}
	case <-testwait.After(t):
		t.Fatal("the call on the reader waited")
	}
	if onReader() {
		t.Fatal("the test goroutine reads as the reader")
	}
}
