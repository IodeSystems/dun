package dund

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// A session whose lock is held (a stuck start, a blocked fan-out) does not
// hold the session list: on 2026-12-11 one such session made every
// ListSessions wait for hours. The list answers in listWait with that
// session as it last was, and the next list, once the lock is free, is fresh.
func TestListAnswersWhileASessionsLockIsHeld(t *testing.T) {
	svc, _, _ := newSvc(t)
	a, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(svc.List(alice)); n != 2 {
		t.Fatalf("%d sessions", n)
	}
	for _, lock := range []string{"actMu", "mu"} {
		ses, _ := svc.Get(alice, a)
		unlock := ses.actMu.Unlock
		if lock == "actMu" {
			ses.actMu.Lock()
		} else {
			ses.mu.Lock()
			unlock = ses.mu.Unlock
		}
		got := make(chan int, 1)
		go func() { got <- len(svc.List(alice)) }()
		n := testwait.Recv(t, "the list with "+lock+" held", 5*time.Second, got)
		if n != 2 {
			t.Errorf("%s held: %d sessions listed", lock, n)
		}
		// The other session's summary is fresh meanwhile.
		other, _ := svc.Get(alice, b)
		if !other.lastSummary().Running {
			t.Errorf("%s held: the other session's summary is not in", lock)
		}
		unlock()
		testwait.Until(t, "the held session's summary after the release", 5*time.Second, func() bool {
			for _, s := range svc.List(alice) {
				if s.ID == a && s.Running {
					return true
				}
			}
			return false
		})
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A session lock held past stuckLockDump writes every goroutine's stack
// to the log, naming the session: the holder is found without a SIGQUIT.
func TestHeldSessionLockDumpsStacks(t *testing.T) {
	oldDump, oldLast := stuckLockDump, dumpLast
	stuckLockDump, dumpLast = 50*time.Millisecond, time.Time{}
	buf := &syncBuf{}
	oldOut := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { stuckLockDump, dumpLast = oldDump, oldLast; log.SetOutput(oldOut) })

	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	ses.actMu.Lock()
	svc.List(alice)
	testwait.Until(t, "the stacks in the log", 5*time.Second, func() bool {
		return strings.Contains(buf.String(), "end of stacks")
	})
	ses.actMu.Unlock()
	out := buf.String()
	for _, want := range []string{"session " + id + "'s locks held", "goroutine ", "its locks are held"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}
