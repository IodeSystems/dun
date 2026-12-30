package harness

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// A dial that fails is dund down (ErrRagDown, "not reachable"); a dund that
// accepts and does not answer by the call's deadline is slow:
// context.DeadlineExceeded, never ErrRagDown (CI ca3580e5: a first ingest
// waited on its index's open, and the note was said "not reachable").
func TestRagLinkTellsDownFromSlow(t *testing.T) {
	dir := t.TempDir()
	_, err := DundRag(filepath.Join(dir, "none.sock")).Ingest(context.Background(), proto.RagIngest{Project: "p", Index: "memories"})
	if !errors.Is(err, ErrRagDown) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("no socket: %v, want ErrRagDown", err)
	}

	sock := filepath.Join(dir, "mute.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	conns := make(chan net.Conn, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- c // read nothing, answer nothing
		}
	}()
	t.Cleanup(func() {
		for {
			select {
			case c := <-conns:
				c.Close()
			default:
				return
			}
		}
	})
	// The bound is the call's own (the memory call's 10s).
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond) // testlint:timer the deadline passing is the case under test, not a failure deadline
	defer cancel()
	_, err = DundRag(sock).Ingest(ctx, proto.RagIngest{Project: "p", Index: "memories"})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrRagDown) {
		t.Fatalf("mute dund: %v, want context.DeadlineExceeded", err)
	}
}
