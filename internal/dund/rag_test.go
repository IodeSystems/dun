package dund

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/proto"
)

// The rag commands go to dund itself: refused when retrieval is not set,
// answered with their reply type when it is.
func TestRagCommandsOverTheSocket(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv := NewServer(svc, UnixPeer)
	go srv.Serve(ln)

	a := dial(t, sock)
	a.send("r0", "", &proto.RagJobs{Index: "memories"})
	if p := a.until(ackOf("r0")).Payload.(*proto.Ack); p.Error == "" {
		t.Fatal("rag_jobs answered with no retrieval set")
	}

	h, err := ragd.Open(t.TempDir(), ragd.Roles{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(time.Second)
	srv.SetRag(h)
	doc := filepath.Join(t.TempDir(), "n.md")
	if err := os.WriteFile(doc, []byte("narwhal tusk survey\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.send("r1", "", &proto.RagIngest{Project: "dun", Index: "docs", Path: doc})
	ing := a.until(func(ev proto.Event) bool { return ev.Re == "r1" })
	if _, ok := ing.Payload.(*proto.RagIngested); !ok {
		t.Fatalf("ingest answered %s %+v", ing.Type, ing.Payload)
	}
	a.send("r1b", "", &proto.RagReembed{Project: "dun", Index: "docs"})
	if p, ok := a.until(func(ev proto.Event) bool { return ev.Re == "r1b" }).Payload.(*proto.Ack); !ok || !strings.Contains(p.Error, "no embed model") {
		t.Fatalf("rag_reembed with no embed model: %+v", p)
	}
	a.send("r2", "", &proto.RagSearch{Project: "dun", Index: "bogus", Query: "narwhal"})
	if p, ok := a.until(func(ev proto.Event) bool { return ev.Re == "r2" }).Payload.(*proto.Ack); !ok || p.Error == "" {
		t.Fatal("an unknown index was not refused")
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		a.send("r3", "", &proto.RagSearch{Project: "dun", Index: "docs", Query: "narwhal"})
		ev := a.until(func(ev proto.Event) bool { return ev.Re == "r3" })
		hits, ok := ev.Payload.(*proto.RagHits)
		if !ok {
			t.Fatalf("search answered %s %+v", ev.Type, ev.Payload)
		}
		if len(hits.Hits) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no hits after 20s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.send("r4", "", &proto.RagSync{Project: "dun", Index: "memories", Files: []proto.RagSyncFile{{Path: doc}}})
	if p, ok := a.until(func(ev proto.Event) bool { return ev.Re == "r4" }).Payload.(*proto.RagSynced); !ok || p.Queued != 1 {
		t.Fatalf("rag_sync answered %+v", p)
	}
	a.send("r5", "", &proto.RagForget{Project: "dun", Index: "docs", Path: doc})
	if p, ok := a.until(func(ev proto.Event) bool { return ev.Re == "r5" }).Payload.(*proto.RagForgotten); !ok || !p.Removed {
		t.Fatalf("rag_forget answered %+v", p)
	}
}

// While retrieval opens in the background (RagOpening), the socket already
// answers, and a rag command waits for it rather than being refused; a
// failed open is said (Carl 2026-12-09: dund opened its socket only after
// walking every index).
func TestRagCommandWaitsForTheOpen(t *testing.T) {
	for _, fail := range []bool{false, true} {
		svc, _, _ := newSvc(t)
		sock := filepath.Join(t.TempDir(), "dund.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		srv := NewServer(svc, UnixPeer)
		srv.RagOpening()
		go srv.Serve(ln)

		a := dial(t, sock)
		a.send("r0", "", &proto.RagJobs{Index: "memories"})
		time.Sleep(100 * time.Millisecond) // the command is waiting now
		if fail {
			srv.RagFailed(errors.New("the embed endpoint is down"))
			p, ok := a.until(ackOf("r0")).Payload.(*proto.Ack)
			if !ok || !strings.Contains(p.Error, "did not open: the embed endpoint is down") {
				t.Fatalf("after a failed open: %+v", p)
			}
		} else {
			h, err := ragd.Open(t.TempDir(), ragd.Roles{}, t.Logf)
			if err != nil {
				t.Fatal(err)
			}
			srv.SetRag(h)
			ev := a.until(func(ev proto.Event) bool { return ev.Re == "r0" })
			if p, ok := ev.Payload.(*proto.Ack); ok && p.Error != "" {
				t.Fatalf("rag_jobs after the open: %s", p.Error)
			}
			h.Close(time.Second)
		}
		ln.Close()
	}
}
