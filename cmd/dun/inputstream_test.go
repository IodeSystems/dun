package main

import (
	"io"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
)

// drain reads users to completion so the scanner goroutine can finish and close
// the channels, then reports the messages it saw.
func drain(t *testing.T, s *inputStream) []string {
	t.Helper()
	var got []string
	for {
		select {
		case c, ok := <-s.users:
			if !ok {
				return got
			}
			got = append(got, c.content)
		case <-testwait.After(t):
			t.Fatal("timed out waiting for the input stream to close")
		}
	}
}

// TestInputStreamEOFIsNotAStop pins the distinction runProgrammatic relies on:
// plain EOF must NOT look like an explicit stop, or a one-shot `dun --engine 'task'`
// exits with its background jobs still in flight and never delivers their
// completion notifications.
func TestInputStreamEOFIsNotAStop(t *testing.T) {
	s := newInputStreamFrom(strings.NewReader(`{"type":"user","content":"hi"}` + "\n"))
	if got := drain(t, s); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("messages = %q, want [hi]", got)
	}
	if s.stopped() {
		t.Fatal("stopped() = true after plain EOF, want false (EOF must drain, not bail)")
	}
}

func TestInputStreamExplicitStop(t *testing.T) {
	for _, kind := range []string{"stop", "quit"} {
		t.Run(kind, func(t *testing.T) {
			s := newInputStreamFrom(strings.NewReader(
				`{"type":"user","content":"hi"}` + "\n" + `{"type":"` + kind + `"}` + "\n"))
			if got := drain(t, s); len(got) != 1 || got[0] != "hi" {
				t.Fatalf("messages = %q, want [hi]", got)
			}
			if !s.stopped() {
				t.Fatalf("stopped() = false after an explicit %s, want true", kind)
			}
		})
	}
}

// TestInputStreamStopEndsReading: input after a stop is ignored — the scanner
// returns rather than blocking on a send nobody will receive.
func TestInputStreamStopEndsReading(t *testing.T) {
	s := newInputStreamFrom(strings.NewReader(
		`{"type":"stop"}` + "\n" + `{"type":"user","content":"after"}` + "\n"))
	if got := drain(t, s); len(got) != 0 {
		t.Fatalf("messages = %q, want none after a stop", got)
	}
	if !s.stopped() {
		t.Fatal("stopped() = false, want true")
	}
}

func TestInputStreamRoutesAnswers(t *testing.T) {
	s := newInputStreamFrom(strings.NewReader(
		`{"type":"answer","value":"yes"}` + "\n" + `{"type":"user","content":"hi"}` + "\n"))
	select {
	case v := <-s.answers:
		if v.Value != "yes" {
			t.Fatalf("answer = %+v, want yes", v)
		}
	case <-testwait.After(t):
		t.Fatal("timed out waiting for the answer event")
	}
	if got := drain(t, s); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("messages = %q, want [hi]", got)
	}
}

// TestInputStreamSkipsJunk: blank lines and non-JSON are ignored rather than
// ending the stream, so a noisy pipe doesn't look like EOF.
func TestInputStreamSkipsJunk(t *testing.T) {
	s := newInputStreamFrom(strings.NewReader(
		"\n" + "not json\n" + `{"type":"unknown"}` + "\n" + `{"type":"user","content":"hi"}` + "\n"))
	if got := drain(t, s); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("messages = %q, want [hi]", got)
	}
	if s.stopped() {
		t.Fatal("stopped() = true, want false")
	}
}

// TestInputStreamResetCallback verifies that a "reset" event invokes the
// callback installed via setResetCb.
func TestInputStreamResetBeforeCallback(t *testing.T) {
	// A reset read before setResetCb used to be dropped silently: the race
	// behind the TestInputStreamResetCallback flake, also open in the product
	// during engine startup (i_1m6xsseth2dmdttmhaatp7, 2026-12-07). Draining
	// the users channel proves the scanner has handled the reset line first.
	s := newInputStreamFrom(strings.NewReader(`{"type":"reset"}` + "\n" + `{"type":"user","content":"after"}` + "\n"))
	if got := drain(t, s); len(got) != 1 || got[0] != "after" {
		t.Fatalf("messages = %q, want [after]", got)
	}
	calls := 0
	s.setResetCb(func() { calls++ })
	if calls != 1 {
		t.Fatalf("reset callback ran %d times on install, want 1", calls)
	}
}

func TestInputStreamResetCallback(t *testing.T) {
	// The events go in after the callback is installed, so this checks the
	// inline path; TestInputStreamResetBeforeCallback checks the queued one.
	pr, pw := io.Pipe()
	s := newInputStreamFrom(pr)
	called := make(chan struct{})
	s.setResetCb(func() { close(called) })
	go func() {
		_, _ = io.WriteString(pw, `{"type":"reset"}`+"\n"+`{"type":"user","content":"after"}`+"\n")
		_ = pw.Close()
	}()
	select {
	case <-called:
	case <-testwait.After(t):
		t.Fatal("reset callback not invoked")
	}
	if got := drain(t, s); len(got) != 1 || got[0] != "after" {
		t.Fatalf("messages = %q, want [after]", got)
	}
}

// An answer no question waits for (a late answer to a closed question, or
// one a client sent with no question open) must not stop the input: the
// reader used to block on the unbuffered answers channel, and every later
// line (the person's next message, an interrupt) was never read, the engine
// idle and its clients waiting (2026-12-08).
func TestInputStreamStrayAnswerDoesNotBlock(t *testing.T) {
	s := newInputStreamFrom(strings.NewReader(
		`{"type":"answer","value":"late","ask_id":"q0"}` + "\n" + `{"type":"user","content":"hi"}` + "\n"))
	if got := drain(t, s); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("messages = %q, want [hi]", got)
	}
}
