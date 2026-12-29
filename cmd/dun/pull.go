package main

// pull.go — the engine's half of the work queue (docs/sessions.md "The
// queue"; docs/notes/work-queue-pull.md). With pull on, the engine asks
// dund for work (proto.Next) from one place (ask), and a turn of its own
// runs only while it holds a slot: from an answer, the grant or the
// person's message, to its next Next that is not Mid. The ledger of what
// it took is its record (harness items.go). A turn that waits on a
// question gives its slot back (Wait) with its items in flight and asks
// for it again (OwnWake) when the wait ends. dund turns pull on (control
// next on) at each attach; with pull off (an older dund) nothing here
// holds anything.

import (
	"context"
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
	// grant; askedMid: a Mid one; askedWait: a Wait one.
	asked, askedOwn, askedMid, askedWait bool
	// slot: the engine holds the slot an answer, the grant or the
	// person's message gave, until it sends a Next that is not Mid.
	slot bool
	// inflight are the items taken and not yet committed; last is the
	// newest committed.
	inflight map[string]bool
	last     string
	// due: dund said an item waits for the running turn (NextDue).
	due bool
	// turn: a turn runs; asking: it waits on a question; idle: the loop
	// is at its select with nothing to run; own: it has a turn of its
	// own to run; back: a turn whose question was answered waits for its
	// slot again.
	turn, asking, idle, own, back bool
}

// engineCaps are this engine's capabilities (Ready, the link hello).
var engineCaps = []string{proto.CapPrivateTmp, proto.CapPull}

var enginePull = newPuller()

func newPuller() *puller { return &puller{poke: make(chan struct{}, 1), inflight: map[string]bool{}} }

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
func (p *puller) resume(on bool) {
	p.on.Store(on)
	p.mu.Lock()
	p.asked = false // that dund never read it, or a new one asks again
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

// waitsOnQuestion notes a turn waiting on a question: its slot goes back
// (Next wait, which dund answers with nothing) while it waits, and it
// asks for one again when the wait ends (Next own_wake). Items it took
// and has not committed stay in flight across the wait: they are the
// turn's, written when it goes on (a tool result carries them). Writing
// them now would put a message between the question's call and its
// result, the order a provider refuses (harness.AskAs).
//
// ctx is the question's: the wait for the slot is on its turn's (a
// question that times out or is withdrawn ends its own ctx, and the turn
// goes on, in a slot).
func (p *puller) waitsOnQuestion(ctx context.Context) (done func()) {
	tctx := turnCtxOf(ctx)
	p.mu.Lock()
	p.asking = true
	p.mu.Unlock()
	p.ask()
	return func() {
		p.mu.Lock()
		p.asking, p.back = false, true
		p.mu.Unlock()
		p.waitSlot(tctx)
		p.mu.Lock()
		p.back = false
		p.mu.Unlock()
	}
}

// waitSlot blocks a running turn until it holds a slot again (pull on).
func (p *puller) waitSlot(ctx context.Context) {
	for p.on.Load() {
		p.mu.Lock()
		ok := p.slot
		if !ok {
			p.own = true
		}
		p.mu.Unlock()
		if ok {
			return
		}
		p.ask()
		select {
		case <-ctx.Done():
			return
		case <-p.poke:
			p.wake() // the loop's too
		}
	}
}

// ask is the one place a Next is sent: none while one is out (but a wait
// for a grant replaces an idle one) or while an item is not committed,
// unless a turn waits on a question or for its slot after one: its items
// stay in flight, and dund hands them no second time (a Wait Next gets
// nothing; an item handed again while in flight is the grant, take).
func (p *puller) ask() {
	if !p.on.Load() {
		return
	}
	p.mu.Lock()
	if (len(p.inflight) > 0 && !p.asking && !p.back) || p.emit == nil {
		p.mu.Unlock()
		return
	}
	var n proto.Next
	switch {
	case p.asking:
		if p.asked && p.askedWait {
			p.mu.Unlock()
			return
		}
		n.Wait = true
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
	p.asked, p.askedOwn, p.askedMid, p.askedWait = true, n.OwnWake, n.Mid, n.Wait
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
	p.asked, p.askedOwn, p.askedMid, p.askedWait = false, false, false, false
	if item != "" || grant {
		p.slot, p.own = true, false
	}
	if item != "" {
		p.inflight[item] = true
	}
	asking := p.asking
	p.mu.Unlock()
	p.wake() // the loop runs what it has now, and asks again when idle
	if asking {
		p.ask() // the answer to a Next before its Wait: dund dropped the Wait as stale
	}
}

// person is the person's message or answer read: it takes a slot past the
// cap (dund's Take), and the Next out is void.
func (p *puller) person() {
	if !p.on.Load() {
		return
	}
	p.mu.Lock()
	p.read = p.seq
	p.asked, p.askedOwn, p.askedMid, p.askedWait = false, false, false, false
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
		flying := p.inflight[id]
		p.mu.Unlock()
		if flying {
			// Taken before a question's wait and not yet written: dund
			// hands it again as the head. It is the turn's: this is its
			// slot back.
			p.answered("", true)
			return false
		}
		p.mu.Lock()
		p.read = p.seq
		p.asked, p.askedOwn, p.askedMid, p.askedWait = false, false, false, false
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

type turnCtxKey struct{}

// withTurnCtx marks ctx as a turn's (beginTurn): what a question's own
// ctx, derived from it, ends (its timeout, End) is not the turn.
func withTurnCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnCtxKey{}, ctx)
}

// turnCtxOf is the turn's ctx ctx derives from; ctx outside a turn.
func turnCtxOf(ctx context.Context) context.Context {
	if t, ok := ctx.Value(turnCtxKey{}).(context.Context); ok {
		return t
	}
	return ctx
}
