package bgwork

import (
	"sync/atomic"
	"testing"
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
