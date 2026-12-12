package testwait

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestWithin(t *testing.T) {
	var n atomic.Int32
	if !Within(time.Second, func() bool { return n.Add(1) >= 3 }) {
		t.Fatal("a state that comes was not seen")
	}
	if Within(20*time.Millisecond, func() bool { return false }) {
		t.Fatal("a state that never comes was seen")
	}
}

func TestRecv(t *testing.T) {
	ch := make(chan int, 1)
	ch <- 7
	if got := Recv(t, "seven", time.Second, ch); got != 7 {
		t.Fatalf("got %d", got)
	}
}

func TestNever(t *testing.T) {
	Never(t, "false", 10*time.Millisecond, func() bool { return false })
}
