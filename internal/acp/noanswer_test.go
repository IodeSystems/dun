package acp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
)

// A dund that takes the connection and never answers the hello (the
// 2026-12-11 hang) is said to the editor as session/new's JSON-RPC error,
// within helloWait, with what to run: before, the bridge waited a create's
// 4 minutes, the editor gave up first, and the desk showed only "the
// connection closed".
func TestNewSessionSaysDundDoesNotAnswer(t *testing.T) {
	old := helloWait
	helloWait = 200 * time.Millisecond
	t.Cleanup(func() { helloWait = old })
	t.Setenv("DUN_HOME", t.TempDir())

	dial := func() (net.Conn, error) {
		mine, theirs := net.Pipe()
		go func() { _, _ = io.Copy(io.Discard, theirs) }() // reads, never answers
		t.Cleanup(func() { theirs.Close() })
		return mine, nil
	}
	agentIn, editorOut := io.Pipe()
	editorIn, agentOut := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Serve(agentIn, agentOut, dial, slog.New(slog.NewTextHandler(io.Discard, nil)), "test", Options{})
	}()
	cc := sdk.NewClientSideConnection(&fakeEditor{}, editorOut, editorIn)
	cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		editorOut.Close()
		agentOut.Close()
		<-done
	})
	if _, err := cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	_, err := cc.NewSession(ctx, sdk.NewSessionRequest{Cwd: t.TempDir(), McpServers: []sdk.McpServer{}})
	if err == nil {
		t.Fatal("session/new succeeded against a dund that does not answer")
	}
	var re *sdk.RequestError
	msg := err.Error()
	if errors.As(err, &re) {
		msg = re.Message
	}
	for _, want := range []string{"dund isn't answering at", "dund.sock", "(since ", "run `dun doctor`"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the editor's error lacks %q: %s", want, msg)
		}
	}
}
