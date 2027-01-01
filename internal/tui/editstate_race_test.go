package tui

import (
	"fmt"
	"sync"
	"testing"
)

// Several goroutines drive the real editState entry points at once:
// editKey on per-goroutine editBufs, and edits.do wrappers around
// forget, pushUndo and noteTyped. The lock-assuming internals are
// called only through editKey and do, as in production. Without the
// mutex in editKey and do, the shared kills ring, last/lastID and
// undo map race here under go test -race.
func TestEditState_ConcurrentAccess(t *testing.T) {
	edits = &editState{}

	const goroutines = 8
	const iterations = 200
	keys := []string{"ctrl+w", "ctrl+y", "ctrl+_", "ctrl+h", "ctrl+k", "ctrl+u", "alt+backspace"}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			id := fmt.Sprintf("hammer-%d", g)
			for i := range iterations {
				e := editBuf{buf: []rune("hello world foo"), cur: 15, lo: 0, hi: 15}
				editKey(id, keys[i%len(keys)], &e)

				edits.do(func(st *editState) {
					st.pushUndo(id, editSnap{buf: []rune("before"), cur: 6})
				})
				// A fresh id each time, so noteTyped's same-field run
				// check never short-circuits the pushUndo inside it.
				uniq := fmt.Sprintf("%s-%d", id, i)
				edits.do(func(st *editState) {
					st.noteTyped(uniq, editSnap{buf: []rune("before"), cur: 6}, []rune("before!"))
				})
				edits.do(func(st *editState) { st.forget(id) })
				if i%7 == 0 {
					edits.do(func(st *editState) { st.forget(composerID) })
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	// Clean slate for the sequential checks: every goroutine has done.
	edits = &editState{}

	// Kill, then yank puts the kill back.
	e := editBuf{buf: []rune("hello world"), cur: 11, lo: 0, hi: 11}
	if !editKey("field", "ctrl+w", &e) {
		t.Fatalf("ctrl+w was not an editing key")
	}
	if got := string(e.buf); got != "hello " {
		t.Fatalf("kill: %q, want %q", got, "hello ")
	}
	if !editKey("field", "ctrl+y", &e) {
		t.Fatalf("ctrl+y was not an editing key")
	}
	if got := string(e.buf); got != "hello world" {
		t.Fatalf("yank: %q, want %q", got, "hello world")
	}

	// Undo takes the yank back, then the kill.
	editKey("field", "ctrl+_", &e)
	if got := string(e.buf); got != "hello " {
		t.Fatalf("undo of yank: %q, want %q", got, "hello ")
	}
	editKey("field", "ctrl+_", &e)
	if got := string(e.buf); got != "hello world" {
		t.Fatalf("undo of kill: %q, want %q", got, "hello world")
	}

	// noteTyped through do records a typing step undo can take back.
	edits.do(func(st *editState) {
		st.noteTyped("typed", editSnap{buf: []rune("a"), cur: 1}, []rune("ab"))
	})
	te := editBuf{buf: []rune("ab"), cur: 2, lo: 0, hi: 2}
	editKey("typed", "ctrl+_", &te)
	if got := string(te.buf); got != "a" {
		t.Fatalf("undo of typed text: %q, want %q", got, "a")
	}

	// pushUndo through do records a step, and forget through do drops
	// it, so undo after forget changes nothing.
	edits.do(func(st *editState) {
		st.pushUndo("pushed", editSnap{buf: []rune("xyz"), cur: 3})
	})
	pe := editBuf{buf: []rune("abc"), cur: 3, lo: 0, hi: 3}
	editKey("pushed", "ctrl+_", &pe)
	if got := string(pe.buf); got != "xyz" {
		t.Fatalf("undo of pushed state: %q, want %q", got, "xyz")
	}
	edits.do(func(st *editState) {
		st.pushUndo("forgotten", editSnap{buf: []rune("xyz"), cur: 3})
	})
	edits.do(func(st *editState) { st.forget("forgotten") })
	fe := editBuf{buf: []rune("abc"), cur: 3, lo: 0, hi: 3}
	editKey("forgotten", "ctrl+_", &fe)
	if got := string(fe.buf); got != "abc" {
		t.Fatalf("undo after forget: %q, want %q", got, "abc")
	}
}
