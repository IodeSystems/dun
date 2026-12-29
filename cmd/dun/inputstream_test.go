package main

import (
	"io"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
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

// A user message no one takes yet does not stop the reader: the peer_reply
// after it reaches replyFn while the message waits in the queue. Until
// 2026-12-28 the reader sent on users itself, so the reply behind a first
// message waited until harness.Start returned (the server grace, 5 s).
func TestInputStreamReplyPassesAQueuedMessage(t *testing.T) {
	pr, pw := io.Pipe()
	s := newInputStreamFrom(pr)
	replied := make(chan string, 1)
	s.setReplyFn(func(line []byte) { replied <- string(line) })
	go func() {
		_, _ = io.WriteString(pw, `{"type":"user","content":"first"}`+"\n"+`{"type":"peer_reply","rid":"r1"}`+"\n")
	}()
	select {
	case l := <-replied:
		if !strings.Contains(l, `"r1"`) {
			t.Fatalf("reply %q", l)
		}
	case <-testwait.After(t):
		t.Fatal("the peer_reply behind an untaken message was not read")
	}
	_ = pw.Close()
	if got := drain(t, s); len(got) != 1 || got[0] != "first" {
		t.Fatalf("messages = %q, want [first]", got)
	}
}

// User messages reach users in the order read. One read while another is
// queued joins the queue: it is not offered to the running turn
// (midTurn) or to an open question (replyAsk) ahead of the earlier one.
func TestInputStreamUserOrder(t *testing.T) {
	pr, pw := io.Pipe()
	s := newInputStreamFrom(pr)
	replied := make(chan struct{}, 4)
	s.setReplyFn(func([]byte) { replied <- struct{}{} })
	write := func(l string) {
		t.Helper()
		if _, err := io.WriteString(pw, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	// A peer_reply after each line proves the reader got past it.
	read := func() {
		t.Helper()
		write(`{"type":"peer_reply"}`)
		select {
		case <-replied:
		case <-testwait.After(t):
			t.Fatal("the reader stopped")
		}
	}
	write(`{"type":"user","content":"a"}`)
	read()
	took := 0
	s.setMidTurn(func(userMsg) bool { took++; return true })
	done := s.asking("q1")
	defer done()
	for _, c := range []string{"b", "c", "d"} {
		write(`{"type":"user","content":"` + c + `"}`)
		read()
	}
	_ = pw.Close()
	if got := strings.Join(drain(t, s), ","); got != "a,b,c,d" {
		t.Fatalf("messages = %q, want a,b,c,d", got)
	}
	if took != 0 {
		t.Fatalf("the turn took %d messages read behind a queued one", took)
	}
	select {
	case a := <-s.answers:
		t.Fatalf("a message behind a queued one answered the question: %+v", a)
	default:
	}
}
