package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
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
		d := startCrossDund(t, newExe, llm.URL, "--dun", newExe) // its engines this build too
		stop, seqs := d.promptVia(t, newExe, "hello", 2)
		if stop != sdk.StopReasonEndTurn {
			t.Fatalf("stop %q", stop)
		}
		if len(seqs) < 2 { // the person's message and the reply
			t.Fatalf("record seqs %v: want one per entry", seqs)
		}
		for i := 1; i < len(seqs); i++ {
			if seqs[i] <= seqs[i-1] {
				t.Fatalf("record seqs %v do not rise", seqs)
			}
		}
	})
	t.Run("the release's dund", func(t *testing.T) {
		old := testfixture.Release(t, crossRelease)
		d := startCrossDund(t, old, llm.URL, "--dun", old) // its engines the release too
		stop, seqs := d.promptVia(t, newExe, "hello", 0)
		if stop != sdk.StopReasonEndTurn || len(seqs) != 0 {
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

// promptVia runs `exe acp` against d, makes a session and prompts text in
// it; it returns the stop reason and the record seqs the editor was sent
// once it has want of them (0: at the prompt's answer).
func (d *crossDund) promptVia(t *testing.T, exe, text string, want int) (sdk.StopReason, []uint64) {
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
	defer func() {
		stdin.Close()
		select {
		case <-exited:
		case <-time.After(10 * time.Second): // testlint:timer a stop grace before a kill in cleanup, not a failure
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			t.Logf("%s acp stderr:\n%s", exe, stderr.String())
		}
	}()
	ed := &seqEditor{}
	cc := sdk.NewClientSideConnection(ed, stdin, stdout)
	cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	if _, err := cc.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	ns, err := cc.NewSession(ctx, sdk.NewSessionRequest{Cwd: t.TempDir(), McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	res, err := cc.Prompt(ctx, sdk.PromptRequest{SessionId: ns.SessionId, Prompt: []sdk.ContentBlock{sdk.TextBlock(text)}})
	if err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if want > 0 { // the editor may read the updates after the answer
		testwait.Eventually(t, func() bool { ed.mu.Lock(); defer ed.mu.Unlock(); return len(ed.seqs) >= want })
	}
	ed.mu.Lock()
	defer ed.mu.Unlock()
	return res.StopReason, append([]uint64(nil), ed.seqs...)
}
