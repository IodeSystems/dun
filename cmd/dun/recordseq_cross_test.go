package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/std/testwait"
)

// The record seq end to end (docs/dun-acp.md "The incremental load"): a
// prompt through this build's bridge, dund and engine reaches the editor
// with each committed entry's record seq, rising; through the release's
// dund (and so its engine) the same prompt ends as it did, with none.
// After a dund restart, session/load's replay carries the same seqs
// (they are the record's, not dund's log's).
func TestRecordSeq_EndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("runs two dunds")
	}
	t.Parallel()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	newExe := testDun(t)

	t.Run("this dund", func(t *testing.T) {
		home, err := os.MkdirTemp("", "dx") // short: socket paths
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(home) })
		d := startCrossDundIn(t, home, newExe, llm.URL, "--dun", newExe) // its engines this build too
		a := startACP(t, d, newExe)
		cwd := t.TempDir()
		sid := a.newSession(cwd)
		if stop := a.prompt(sid, "hello"); stop != sdk.StopReasonEndTurn {
			t.Fatalf("stop %q", stop)
		}
		live := a.seqs(2) // the person's message and the reply
		for i := 1; i < len(live); i++ {
			if live[i] <= live[i-1] {
				t.Fatalf("record seqs %v do not rise", live)
			}
		}
		a.close()
		d.stop()

		d = startCrossDundIn(t, home, newExe, llm.URL, "--dun", newExe) // the restart
		a = startACP(t, d, newExe)
		a.load(sid, cwd) // the replay comes before the answer
		if got := a.seqs(0); !slices.Equal(got, live) {
			t.Fatalf("after a dund restart the replay's record seqs are %v; live they were %v", got, live)
		}
	})
	t.Run("the release's dund", func(t *testing.T) {
		old := testfixture.Release(t, crossRelease)
		d := startCrossDund(t, old, llm.URL, "--dun", old) // its engines the release too
		a := startACP(t, d, newExe)
		stop := a.prompt(a.newSession(t.TempDir()), "hello")
		if seqs := a.seqs(0); stop != sdk.StopReasonEndTurn || len(seqs) != 0 {
			t.Fatalf("stop %q, record seqs %v: want end_turn and none", stop, seqs)
		}
	})
}

// seqEditor is an editor that keeps the record seqs it is sent.
type seqEditor struct {
	crossEditor
	mu   sync.Mutex
	seqs []uint64
}

func (e *seqEditor) SessionUpdate(_ context.Context, n sdk.SessionNotification) error {
	if n.Update.SessionInfoUpdate == nil {
		return nil
	}
	m, ok := n.Update.SessionInfoUpdate.Meta.Value()
	var seq uint64
	if raw := m["dun/recordSeq"]; ok && raw != nil && json.Unmarshal(raw, &seq) == nil {
		e.mu.Lock()
		e.seqs = append(e.seqs, seq)
		e.mu.Unlock()
	}
	return nil
}

// acpRun is `exe acp` against a dund, with an editor that keeps the
// record seqs it is sent.
type acpRun struct {
	t     *testing.T
	ctx   context.Context
	cc    *sdk.ClientSideConnection
	ed    *seqEditor
	close func() // stdin closed, the process waited for (killed past a grace); once
}

func startACP(t *testing.T, d *crossDund, exe string) *acpRun {
	t.Helper()
	cmd := exec.Command(exe, "acp")
	cmd.Dir = t.TempDir()
	cmd.Env = d.env
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &syncWriter{w: &stderr}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	var once sync.Once
	a := &acpRun{t: t, ctx: ctx, ed: &seqEditor{}}
	a.close = func() {
		once.Do(func() {
			stdin.Close()
			select {
			case <-exited:
			case <-time.After(10 * time.Second): // testlint:timer a stop grace before a kill, not a failure
				_ = cmd.Process.Kill()
				<-exited
			}
			cancel()
			if t.Failed() {
				t.Logf("%s acp stderr:\n%s", exe, stderr.String())
			}
		})
	}
	t.Cleanup(a.close)
	a.cc = sdk.NewClientSideConnection(a.ed, stdin, stdout)
	a.cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := a.cc.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return a
}

func (a *acpRun) newSession(cwd string) sdk.SessionId {
	a.t.Helper()
	ns, err := a.cc.NewSession(a.ctx, sdk.NewSessionRequest{Cwd: cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		a.t.Fatalf("session/new: %v", err)
	}
	return ns.SessionId
}

func (a *acpRun) prompt(sid sdk.SessionId, text string) sdk.StopReason {
	a.t.Helper()
	res, err := a.cc.Prompt(a.ctx, sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock(text)}})
	if err != nil {
		a.t.Fatalf("session/prompt: %v", err)
	}
	return res.StopReason
}

func (a *acpRun) load(sid sdk.SessionId, cwd string) {
	a.t.Helper()
	if _, err := a.cc.LoadSession(a.ctx, sdk.LoadSessionRequest{SessionId: sid, Cwd: cwd, McpServers: []sdk.McpServer{}}); err != nil {
		a.t.Fatalf("session/load: %v", err)
	}
}

// seqs are the record seqs the editor was sent, once it has want of them
// (0: as they are now).
func (a *acpRun) seqs(want int) []uint64 {
	a.t.Helper()
	if want > 0 { // the editor may read the updates after the answer
		testwait.Eventually(a.t, func() bool { a.ed.mu.Lock(); defer a.ed.mu.Unlock(); return len(a.ed.seqs) >= want })
	}
	a.ed.mu.Lock()
	defer a.ed.mu.Unlock()
	return append([]uint64(nil), a.ed.seqs...)
}
