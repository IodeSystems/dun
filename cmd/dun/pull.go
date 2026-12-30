package main

// pull.go — the engine's half of the work queue (docs/sessions.md "The
// queue"; docs/notes/work-queue-pull.md). With pull on, the engine asks
// dund for work (proto.Next) from one place (ask), and a turn of its own
// runs only while it holds a slot: from an answer, the grant or the
// person's message, to its next Next that is not Mid. The ledger of what
// it took is its record (harness items.go). A turn waiting on a question
// keeps its slot. dund turns pull on (control next on) at each attach;
// with pull off (an older dund) nothing here holds anything.

import (
	"sync"
	"sync/atomic"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

type puller struct {
	on atomic.Bool
	// poke wakes the turn loop when the slot or the work changed.
	poke chan struct{}

	mu   sync.Mutex
	emit func(any)
	h    *harness.Harness
	seq  int64 // the last Next sent
	read int64 // the Seq of the last Next sent before an answer was read
	// asked: a Next is out with no answer read; askedOwn: it asked for a
	// grant; askedMid: a Mid one.
	asked, askedOwn, askedMid bool
	// slot: the engine holds the slot an answer, the grant or the
	// person's message gave, until it sends a Next that is not Mid.
	slot bool
	// inflight are the items taken and not yet committed; last is the
	// newest committed.
	inflight map[string]bool
	last     string
	// due: dund said an item waits for the running turn (NextDue).
	due bool
	// turn: a turn runs; idle: the loop is at its select with nothing to
	// run; own: it has a turn of its own to run.
	turn, idle, own bool
}

// engineCaps are this engine's capabilities (Ready, the link hello).
var engineCaps = []string{proto.CapPrivateTmp, proto.CapPull, proto.CapAnswerItems}

var enginePull = newPuller()

func newPuller() *puller { return &puller{poke: make(chan struct{}, 1), inflight: map[string]bool{}} }

// harness is the bound harness and emitter (nil before start).
func (p *puller) harness() (*harness.Harness, func(any)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.h, p.emit
}

// start binds the puller to the engine's harness and emitter.
func (p *puller) start(h *harness.Harness, emit func(any)) {
	p.mu.Lock()
	p.h, p.emit = h, emit
	p.last = h.LastItem()
	p.mu.Unlock()
	h.SetOnItems(p.committed)
}

// resume turns pull on (dund's NextOn) or off (a dund's attach on the
// link: off until that dund says NextOn; an older one never does). On,
// the pending Next is sent again (a re-exec in place, a dund restart).
// On with a turn running, it asks Mid: the turn began with pull off (a
// question asked again at start, mayRun), and an item queued before it
// (the person's answer to that question) got no due; the turn would wait
// on it for good.
func (p *puller) resume(on bool) {
	p.on.Store(on)
	p.mu.Lock()
	p.asked = false // that dund never read it, or a new one asks again
	if on && p.turn {
		p.due = true
	}
	p.mu.Unlock()
	p.ask()
	p.wake()
}

func (p *puller) wake() {
	select {
	case p.poke <- struct{}{}:
	default:
	}
}

// mayRun: a turn of the engine's own may start now. Pull off: always.
// Pull on without a slot: it asks for the grant, and the loop waits.
func (p *puller) mayRun() bool {
	if !p.on.Load() { // Remove after v0.27.x: a dund that never says NextOn
		return true
	}
	p.mu.Lock()
	ok := p.slot
	if !ok {
		p.own = true
	}
	p.mu.Unlock()
	if !ok {
		p.ask()
	}
	return ok
}

// at notes the loop's state: idle at its select, or looking at its work.
func (p *puller) at(idle bool) {
	p.mu.Lock()
	p.idle = idle
	p.mu.Unlock()
	if idle {
		p.ask()
	}
}

// turnRuns notes a turn running or not (any turn: the person's too).
func (p *puller) turnRuns(on bool) {
	p.mu.Lock()
	p.turn = on
	p.mu.Unlock()
	if on && p.on.Load() {
		p.mu.Lock()
		p.slot = true // a turn runs in its slot; a person's takes one (dund's Take)
		p.mu.Unlock()
	}
}

// ask is the one place a Next is sent: none while one is out (but a wait
// for a grant replaces an idle one) or while an item is not committed.
func (p *puller) ask() {
	if !p.on.Load() {
		return
	}
	p.mu.Lock()
	if len(p.inflight) > 0 || p.emit == nil {
		p.mu.Unlock()
		return
	}
	var n proto.Next
	switch {
	case p.own && !p.slot:
		if p.asked && (p.askedOwn || p.askedMid) {
			p.mu.Unlock()
			return
		}
		n.OwnWake = true
	case p.idle:
		if p.asked && !p.askedMid { // an idle one replaces a Mid one
			p.mu.Unlock()
			return
		}
	case p.due && p.turn:
		if p.asked {
			p.mu.Unlock()
			return
		}
		n.Mid = true
	default:
		p.mu.Unlock()
		return
	}
	p.seq++
	n.Seq, n.Prev, n.Last = p.seq, p.read, p.last
	p.asked, p.askedOwn, p.askedMid = true, n.OwnWake, n.Mid
	p.due = false
	if !n.Mid {
		p.slot = false
	}
	emit := p.emit
	p.mu.Unlock()
	emit(&n)
}

// answered is dund's answer read: an item (id), the grant, or none.
func (p *puller) answered(item string, grant bool) {
	p.mu.Lock()
	p.read = p.seq
	p.asked, p.askedOwn, p.askedMid = false, false, false
	if item != "" || grant {
		p.slot, p.own = true, false
	}
	if item != "" {
		p.inflight[item] = true
	}
	p.mu.Unlock()
	p.wake() // the loop runs what it has now, and asks again when idle
}

// person is the person's message or answer read: it takes a slot past the
// cap (dund's Take), and the Next out is void.
func (p *puller) person() {
	if !p.on.Load() {
		return
	}
	p.mu.Lock()
	p.read = p.seq
	p.asked, p.askedOwn, p.askedMid = false, false, false
	p.slot, p.own = true, false
	p.mu.Unlock()
	p.wake()
}

// take is a work item off the input: false when it is a duplicate (the
// ledger has it, or it is in flight), dropped.
func (p *puller) take(id string) bool {
	p.mu.Lock()
	dup := p.inflight[id] || (p.h != nil && p.h.ItemCommitted(id))
	p.mu.Unlock()
	if dup {
		p.mu.Lock()
		p.read = p.seq
		p.asked, p.askedOwn, p.askedMid = false, false, false
		p.last = id
		p.mu.Unlock()
		p.ask()
		return false
	}
	p.answered(id, false)
	return true
}

// committed is the ledger's word: these items are written. Inside a turn
// it asks for the next one (Mid): an item queued after dund's answer and
// before the turn's state reached dund got no due.
func (p *puller) committed(ids []string) {
	p.mu.Lock()
	for _, id := range ids {
		delete(p.inflight, id)
		p.last = id
	}
	if p.turn && len(ids) > 0 {
		p.due = true
	}
	p.mu.Unlock()
	p.wake()
	p.ask()
}

// control is dund's NextCtl.
func (p *puller) control(action string) {
	switch action {
	case proto.NextDue:
		p.mu.Lock()
		p.due = true
		p.mu.Unlock()
		p.ask()
	case proto.NextGrant:
		p.answered("", true)
	case proto.NextNone:
		p.answered("", false)
	case proto.NextOn: // an engine on stdio: dund read CapPull in its Ready
		p.resume(true)
	}
}

// linkAttachLine is what the engine link writes into the engine's input
// at a dund's attach, after every line of the connection before: read
// there, it turns pull off (resume(false)) in the order of the commands,
// so a NextOn from a gone dund read late does not leave pull on.
const linkAttachLine = `{"type":"link_attach"}`
