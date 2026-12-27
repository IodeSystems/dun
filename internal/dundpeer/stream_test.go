package dundpeer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
)

// linked pairs a to b and waits until both see the link up with b's hello.
func linked(t *testing.T, a, b *testDund) *Link {
	t.Helper()
	pair(t, a, b)
	eventually(t, "the link is up both ways", func() bool {
		return state(a.m, "b") == StateConnected && state(b.m, "a") == StateConnected
	})
	l := a.m.Link("b")
	eventually(t, "b's hello says its streams", func() bool { return l.Serves("echo") })
	return l
}

func TestStreamEchoAndCleanEnd(t *testing.T) {
	a, b := newDund(t, "a"), newDund(t, "b")
	b.m.HandleStream("echo", func(_ context.Context, _ *Link, head json.RawMessage, s *Stream) error {
		if err := s.Write(head); err != nil {
			return err
		}
		for {
			m, err := s.Read()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if string(m) == "fail" {
				return errors.New("told to fail")
			}
			if err := s.Write(append([]byte("re:"), m...)); err != nil {
				return err
			}
			if string(m) == "bye" {
				return nil
			}
		}
	})
	l := linked(t, a, b)
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()

	s, err := l.OpenStream(ctx, "echo", map[string]string{"hi": "there"})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := s.Read(); err != nil || !strings.Contains(string(m), "there") {
		t.Fatalf("head back: %q %v", m, err)
	}
	for _, w := range []string{"one", "two", "bye"} {
		if err := s.Write([]byte(w)); err != nil {
			t.Fatal(err)
		}
		if m, err := s.Read(); err != nil || string(m) != "re:"+w {
			t.Fatalf("got %q %v, want re:%s", m, err, w)
		}
	}
	if _, err := s.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("after the handler returned: %v, want EOF", err)
	}

	// A handler's error reaches the opener.
	s2, err := l.OpenStream(ctx, "echo", "x")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s2.Read()
	_ = s2.Write([]byte("fail"))
	if _, err := s2.Read(); err == nil || !strings.Contains(err.Error(), "told to fail") {
		t.Fatalf("handler error: %v", err)
	}

	// A type nobody serves is refused at the open.
	if _, err := l.OpenStream(ctx, "nope", nil); err == nil {
		t.Fatal("an unserved stream type opened")
	}
}

func TestStreamEndsWithItsLink(t *testing.T) {
	a, b := newDund(t, "a"), newDund(t, "b")
	took := make(chan *Stream, 1)
	b.m.HandleStream("echo", func(_ context.Context, _ *Link, _ json.RawMessage, s *Stream) error {
		took <- s
		<-s.Done()
		return nil
	})
	l := linked(t, a, b)
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	s, err := l.OpenStream(ctx, "echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	far := <-took
	l.Close()
	if _, err := s.Read(); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("this end after the link closed: %v", err)
	}
	select {
	case <-far.Done():
	case <-testwait.After(t):
		t.Fatal("the far end's stream stayed open after the link went")
	}
}
