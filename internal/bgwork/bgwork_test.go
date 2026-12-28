package bgwork

import (
	"sync/atomic"
	"testing"
	"time"
)

// Close waits for what runs, and nothing starts after it.
func TestGroup_CloseWaitsAndRefuses(t *testing.T) {
	var g Group
	release := make(chan struct{})
	var ran atomic.Int32
	for range 3 {
		if !g.Go(func() { <-release; ran.Add(1) }) {
			t.Fatal("refused before Close")
		}
	}
	closed := make(chan struct{})
	go func() { g.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned with goroutines running")
	default:
	}
	close(release)
	<-closed
	if ran.Load() != 3 {
		t.Fatalf("ran %d", ran.Load())
	}
	if g.Go(func() { t.Error("ran after Close") }) || !g.Closed() {
		t.Fatal("started after Close")
	}
}

// CloseWithin returns at its bound while a goroutine runs, refuses new
// ones, and reports true once what runs has ended.
func TestGroup_CloseWithin(t *testing.T) {
	var g Group
	release := make(chan struct{})
	g.Go(func() { <-release })
	if g.CloseWithin(time.Millisecond) { // the bound under test
		t.Fatal("true with a goroutine running")
	}
	if g.Go(func() { t.Error("ran after CloseWithin") }) {
		t.Fatal("started after CloseWithin")
	}
	close(release)
	if !g.CloseWithin(time.Hour) { // past any test deadline: only the end returns it
		t.Fatal("false once it ended")
	}
}
