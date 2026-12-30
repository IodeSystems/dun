package harness

import (
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/procstat"
	"github.com/iodesystems/std/testwait"
)

// OnJobs says quiet once the last job's output is QuietJobEnd old (the
// timer, no other event), and not quiet again at its next output.
func TestJobsQuiet_SaidWhenItTurns(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	var mu sync.Mutex
	var said []bool
	h.cfg.OnJobs = func(_ []JobInfo, quiet bool) {
		mu.Lock()
		said = append(said, quiet)
		mu.Unlock()
	}
	last := func() (bool, int) {
		mu.Lock()
		defer mu.Unlock()
		if len(said) == 0 {
			return false, 0
		}
		return said[len(said)-1], len(said)
	}
	j := testJob(h, 1, "a server")
	j.mu.Lock()
	j.started = time.Now().Add(-QuietJobEnd + 200*time.Millisecond) // quiet in 200ms
	j.mu.Unlock()
	addLiveJob(h, j)
	h.jobsChanged()
	if q, n := last(); q || n != 1 {
		t.Fatalf("at the start: quiet %v, said %d times", q, n)
	}
	testwait.Until(t, "quiet said", 0, func() bool { q, _ := last(); return q })
	if _, err := j.Write([]byte("listening\n")); err != nil {
		t.Fatal(err)
	}
	if q, _ := last(); q {
		t.Fatal("the job printed: still said quiet")
	}
}

// Writes, job changes and the quiet timer racing: each word said is the
// state at its saying, and the last said matches the state at the end
// (one mutex across compute, say and arm). Run under -race.
func TestJobsQuiet_RacingSaysTheLast(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	var mu sync.Mutex
	var last bool
	h.cfg.OnJobs = func(_ []JobInfo, quiet bool) {
		mu.Lock()
		last = quiet
		mu.Unlock()
	}
	j := testJob(h, 1, "a server")
	j.mu.Lock()
	j.started = time.Now().Add(-QuietJobEnd + 20*time.Millisecond)
	j.mu.Unlock()
	addLiveJob(h, j)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if i%2 == 0 {
					_, _ = j.Write([]byte("x\n"))
				} else {
					h.jobsChanged()
				}
			}
		}()
	}
	wg.Wait()
	h.jobsChanged() // the last word, after the writes
	mu.Lock()
	got := last
	mu.Unlock()
	if want := h.jobsQuiet(); got != want {
		t.Fatalf("last said quiet %v, the state %v", got, want)
	}
}

// A quiet job that goes busy (CPU) without printing turns quiet false at
// the next re-check: nothing else would say it.
func TestJobsQuiet_BusyAgainTurnsItBack(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	h.quietEvery = 20 * time.Millisecond
	s := &busySampler{pgid: 100, rated: procstat.Usage{Rated: true, ReadBps: -1, WritBps: -1}}
	h.procs = s
	var mu sync.Mutex
	var last bool
	h.cfg.OnJobs = func(_ []JobInfo, quiet bool) {
		mu.Lock()
		last = quiet
		mu.Unlock()
	}
	said := func() bool { mu.Lock(); defer mu.Unlock(); return last }
	j := testJob(h, 1, "a server")
	j.mu.Lock()
	j.pgid = 100
	j.started = time.Now().Add(-2 * QuietJobEnd)
	j.mu.Unlock()
	addLiveJob(h, j)
	h.jobsChanged()
	if !said() {
		t.Fatal("a silent, idle job not said quiet")
	}
	s.mu.Lock()
	s.rated = procstat.Usage{Rated: true, CPU: 90}
	s.mu.Unlock()
	testwait.Until(t, "busy again said", 0, func() bool { return !said() })
}

// A quiet job printing only Ignore's noise stays quiet and sends no jobs
// event: noise is not activity (outAt stays), so Write says nothing.
func TestJobsQuiet_NoiseSaysNothing(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	var mu sync.Mutex
	var said []bool
	h.cfg.OnJobs = func(_ []JobInfo, quiet bool) {
		mu.Lock()
		said = append(said, quiet)
		mu.Unlock()
	}
	j := testJob(h, 1, "a server")
	j.mu.Lock()
	j.mon = bgMonitor{Ignore: regexp.MustCompile(`^DEBUG`)}
	j.started = time.Now().Add(-2 * QuietJobEnd)
	j.mu.Unlock()
	addLiveJob(h, j)
	h.jobsChanged()
	mu.Lock()
	n := len(said)
	mu.Unlock()
	if n != 1 || !said[0] {
		t.Fatalf("said %v, want [true]", said)
	}
	for range 20 {
		_, _ = j.Write([]byte("DEBUG tick\n"))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(said) != 1 || !h.quietSaid.Load() {
		t.Fatalf("noise said %v", said)
	}
}
