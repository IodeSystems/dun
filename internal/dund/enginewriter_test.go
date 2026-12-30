package dund

import (
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// deafEngine is a running engine that never reads its input: a write
// blocks, as one into a full pipe does, until the engine is killed.
type deafEngine struct {
	Engine
	pw *io.PipeWriter
}

func (d *deafEngine) Stdin() io.Writer { return d.pw }
func (d *deafEngine) Kill() {
	if d.pw != nil {
		_ = d.pw.CloseWithError(io.ErrClosedPipe) // the process gone: its pipe breaks
	}
	d.Engine.Kill()
}

// An engine that never reads its input blocks no sender and no stop:
// sends go to the writer's queue and, once it is full, get an error;
// stop kills after stopGrace. Before the writer, a send blocked holding
// the session's mu, and stop waited on it before its timer.
func TestEngineNotReadingBlocksNoStop(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	_, pw := io.Pipe() // its read side is never read
	ses.mu.Lock()
	deaf := &deafEngine{Engine: ses.eng, pw: pw}
	ses.eng = deaf
	ses.setWriter(deaf)
	ses.mu.Unlock()

	sent := make(chan error, 1)
	go func() {
		for i := 0; i <= engWriterCap+1; i++ {
			if err := ses.sendIfRunning(proto.NewCommand("", &proto.User{Content: "hi"})); err != nil {
				sent <- err
				return
			}
		}
		sent <- nil
	}()
	if err := testwait.Recv(t, "the sends to an engine not reading", 0, sent); !errors.Is(err, errEngineFull) {
		t.Fatalf("sends to an engine not reading: %v, want %v", err, errEngineFull)
	}

	stopped := make(chan struct{}, 1)
	go func() { ses.stop(); stopped <- struct{}{} }()
	testwait.Recv(t, "the stop of an engine not reading", 0, stopped)
	if !slices.Contains(sp.received(), "kill") {
		t.Fatalf("stopped without a kill: %v", sp.received())
	}
	if err := ses.sendIfRunning(proto.NewCommand("", &proto.User{Content: "after"})); err == nil {
		t.Fatal("a send after the stop went")
	}
}

// The writer writes lines in the order they were put, and a put after
// close is refused.
func TestEngWriterOrderAndClose(t *testing.T) {
	pr, pw := io.Pipe()
	w := newEngWriter(pw, "s")
	go func() {
		for _, l := range []string{"a\n", "b\n", "c\n"} {
			if err := w.put(engLine{b: []byte(l)}); err != nil {
				t.Error(err)
			}
		}
		w.close(errEngineGone)
		if err := w.put(engLine{b: []byte("d\n")}); !errors.Is(err, errEngineGone) {
			t.Errorf("a put after close: %v", err)
		}
	}()
	got := make([]byte, 6)
	if _, err := io.ReadFull(pr, got); err != nil || string(got) != "a\nb\nc\n" {
		t.Fatalf("read %q, %v", got, err)
	}
}

// Sends racing a Detach: each one that said sent reached the engine
// before it was handed on, and each other one was told it did not go.
func TestDetachRacingSends(t *testing.T) {
	svc, sp, _ := newLinkSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	testwait.Until(t, "the engine adoptable", 0, ses.adoptable)
	type res struct {
		text string
		err  error
	}
	out := make(chan res, 64)
	for g := 0; g < 4; g++ {
		go func() {
			for i := 0; i < 16; i++ {
				text := "m" + strconv.Itoa(g) + "-" + strconv.Itoa(i)
				out <- res{text, ses.sendIfRunning(proto.NewCommand("", &proto.User{Content: text}))}
			}
		}()
	}
	svc.Detach()
	var sent []string
	for n := 0; n < 64; n++ {
		r := testwait.Recv(t, "a send's result", 0, out)
		switch {
		case r.err == nil:
			sent = append(sent, "user "+id+": "+r.text)
		case !errors.Is(r.err, errDetaching) && !errors.Is(r.err, errEngineGone) && !strings.Contains(r.err.Error(), "not running"):
			t.Errorf("%s: %v", r.text, r.err)
		}
	}
	testwait.Until(t, "every send said sent at the engine", 0, func() bool {
		got := sp.received()
		for _, s := range sent {
			if !slices.Contains(got, s) {
				return false
			}
		}
		return true
	})
}

// A send once the input closed for a detach is refused, not queued to be
// lost with the engine handed on.
func TestSendAfterDetachStartsIsRefused(t *testing.T) {
	svc, _, _ := newLinkSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	testwait.Until(t, "the engine adoptable", 0, ses.adoptable)
	ses.closeInput(errDetaching)
	if err := ses.sendIfRunning(proto.NewCommand("", &proto.User{Content: "late"})); !errors.Is(err, errDetaching) {
		t.Fatalf("a send after the detach began: %v, want %v", err, errDetaching)
	}
}

// Engine A's line that fails after B is attached undoes nothing of B's:
// B's message stays pending. A's failed func runs: it puts A's command
// back in the queue, which is no engine's.
func TestALateFailureSparesB(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	_, pwA := io.Pipe() // A never reads: its line waits in its writer
	ses.mu.Lock()
	a := &deafEngine{Engine: ses.eng, pw: pwA}
	ses.eng = a
	ses.setWriter(a)
	ewA := ses.ew
	released := false
	if err := ses.writeOr(proto.NewCommand("", &proto.User{Content: "to A"}), func(bool) { released = true }, nil); err != nil {
		t.Fatal(err)
	}
	b := &deafEngine{Engine: a.Engine, pw: nil}
	ses.eng = b
	ses.ew.close(errEngineGone)
	ses.ew = newEngWriter(io.Discard, ses.id) // B reads everything
	if err := ses.write(proto.NewCommand("", &proto.User{Content: "to B"})); err != nil {
		t.Fatal(err)
	}
	ses.mu.Unlock()
	_ = pwA.CloseWithError(io.ErrClosedPipe) // A's line fails now, B attached
	testwait.Until(t, "A's writer done", 0, func() bool { return ewA.wait(0) })
	ses.mu.Lock()
	defer ses.mu.Unlock()
	ses.actMu.Lock()
	pending := ses.act.UserPending
	ses.actMu.Unlock()
	// A's command is put back (failed runs whatever the engine: the
	// put-back is the queue's); B's marks stay.
	if !pending || !released {
		t.Fatalf("A's late failure: B's pending %v (want true), A's failed run %v (want true)", pending, released)
	}
}
