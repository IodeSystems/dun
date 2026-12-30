package dund

import (
	"errors"
	"fmt"
	"io"
	"log"
	"sync/atomic"
	"time"
)

// engWriterCap is how many lines wait for an engine that is not reading.
// A command is one line; a working engine reads each as it comes.
const engWriterCap = 256

// errEngineFull: the engine is not reading its input and engWriterCap
// lines already wait.
var errEngineFull = fmt.Errorf("the engine is not reading its input (%d commands wait)", engWriterCap)

// errEngineGone: the engine ended (or was replaced); its writer takes
// nothing more.
var errEngineGone = errors.New("engine not running")

// errDetaching: dund is handing its engines to the next dund (Detach);
// a command now would not reach the engine, and no dund would replay it.
var errDetaching = errors.New("dund is restarting: the command was not sent; send it again")

// engWriter is the one writer of an engine's input. Senders put lines
// under the session's mu and never write: a full pipe (an engine that is
// not reading) blocks only this goroutine, never mu, so stop() still
// reaches its kill. A put line is sent as a write into the pipe was
// before: neither says the engine read it. Lines go in the order put.
// put and close run under the session's mu, so neither races the other.
type engWriter struct {
	ch     chan engLine
	sid    string
	closed error // the session's mu: why it takes nothing more (nil: open)
	full   bool  // the session's mu: a full episode is logged; a put that goes ends it
	err    atomic.Pointer[error]
	done   chan struct{} // closed when run has returned: every line written or failed
}

// engLine is one line, its kind for the log, what undoes its marks
// should it not go (undo checks its engine is still the session's), and
// what runs once it is written (wrote: the push cursor's, pushItem).
type engLine struct {
	b     []byte
	kind  string
	undo  func()
	wrote func()
}

func newEngWriter(dst io.Writer, sid string) *engWriter {
	w := &engWriter{ch: make(chan engLine, engWriterCap), sid: sid, done: make(chan struct{})}
	go w.run(dst)
	return w
}

func (w *engWriter) run(dst io.Writer) {
	defer close(w.done)
	for l := range w.ch {
		if w.err.Load() == nil {
			if _, err := dst.Write(l.b); err != nil {
				w.err.Store(&err)
			}
		}
		if p := w.err.Load(); p != nil {
			log.Printf("dund: session %s: a %s command did not reach the engine: %v", w.sid, l.kind, *p)
			if l.undo != nil {
				l.undo() // not written: as a failed write did
			}
		} else if l.wrote != nil {
			l.wrote()
		}
	}
}

// put queues l (the session's mu held). It does not block: a full queue,
// a closed writer or one that failed is the sender's error.
func (w *engWriter) put(l engLine) error {
	if w.closed != nil {
		return w.closed
	}
	if p := w.err.Load(); p != nil {
		return *p
	}
	select {
	case w.ch <- l:
		w.full = false
		return nil
	default:
		return errEngineFull
	}
}

// close ends the writer (the session's mu held): a put after it gets why.
// What was put is still written, or undone if the engine is gone.
func (w *engWriter) close(why error) {
	if w.closed == nil {
		w.closed = why
		close(w.ch)
	}
}

// wait waits, at most d, for every line put before close to be written
// or failed (close first). A detach hands the engine on only after its
// input went.
func (w *engWriter) wait(d time.Duration) bool {
	select {
	case <-w.done:
		return true
	case <-time.After(d):
		return false
	}
}
