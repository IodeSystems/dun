package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// linkDir is a short directory for a link's socket (sun_path is ~104 bytes).
func linkDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "el")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func testLink(t *testing.T) *engineLink {
	t.Helper()
	l, err := listenLink(linkDir(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

// emitN writes n token events numbered from first.
func emitN(l *engineLink, first, n int) {
	for i := first; i < first+n; i++ {
		ev := proto.NewEvent(&proto.Token{Text: "t" + strconv.Itoa(i)})
		b, _ := json.Marshal(ev)
		_, _ = l.Write(append(b, '\n'))
	}
}

type linkDialer struct {
	t  *testing.T
	c  net.Conn
	sc *bufio.Scanner
}

func dialLink(t *testing.T, l *engineLink) (*linkDialer, proto.LinkHello) {
	t.Helper()
	c, err := net.Dial("unix", l.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	d := &linkDialer{t: t, c: c, sc: bufio.NewScanner(c)}
	d.sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var h proto.LinkHello
	if err := json.Unmarshal([]byte(d.line()), &h); err != nil || h.Type != proto.LinkHelloType {
		t.Fatalf("hello: %v %+v", err, h)
	}
	return d, h
}

func (d *linkDialer) line() string {
	d.t.Helper()
	_ = d.c.SetReadDeadline(testwait.Deadline(d.t))
	if !d.sc.Scan() {
		d.t.Fatalf("link: no line: %v", d.sc.Err())
	}
	return d.sc.Text()
}

func (d *linkDialer) send(v any) {
	d.t.Helper()
	b, _ := json.Marshal(v)
	if _, err := d.c.Write(append(b, '\n')); err != nil {
		d.t.Fatal(err)
	}
}

// until reads lines up to link_live: the seqs and texts of the events.
func (d *linkDialer) replay() (seqs []uint64, texts []string, other []string) {
	d.t.Helper()
	for {
		ln := d.line()
		if ln == proto.LinkLiveLine {
			return
		}
		if ln == proto.LinkOkLine {
			continue
		}
		if strings.HasPrefix(ln, "{") {
			other = append(other, ln)
			continue
		}
		n, ev, _ := strings.Cut(ln, " ")
		seq, _ := strconv.ParseUint(n, 10, 64)
		var e proto.Event
		_ = json.Unmarshal([]byte(ev), &e)
		if tok, ok := e.Payload.(*proto.Token); ok {
			seqs, texts = append(seqs, seq), append(texts, tok.Text)
		} else {
			other = append(other, n+" "+e.Type)
		}
	}
}

func wantTokens(t *testing.T, got []string, from, to int) {
	t.Helper()
	var want []string
	for i := from; i <= to; i++ {
		want = append(want, "t"+strconv.Itoa(i))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tokens = %v, want t%d..t%d", got, from, to)
	}
}

// waitDetached waits until the engine saw the dialer go.
func waitDetached(t *testing.T, l *engineLink) {
	t.Helper()
	testwait.Until(t, "the link to detach", 0, func() bool { return !l.connected() })
}

// A resume after seq N sends N+1 on, each once: what the first dund acked
// is not sent again, what it did not take and what came in the gap is.
func TestLinkResumeAfterSeqNoLossNoDup(t *testing.T) {
	l := testLink(t)
	emitN(l, 1, 10)
	d, h := dialLink(t, l)
	if h.Seq != 10 || h.Acked != 0 || h.Pid != os.Getpid() || h.Link != proto.LinkVersion || h.Proto != proto.Version {
		t.Fatalf("hello = %+v", h)
	}
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: 0})
	seqs, texts, _ := d.replay()
	wantTokens(t, texts, 1, 10)
	if seqs[0] != 1 || seqs[9] != 10 {
		t.Fatalf("seqs = %v", seqs)
	}
	emitN(l, 11, 2) // live
	for i, want := range []string{"11 ", "12 "} {
		if ln := d.line(); !strings.HasPrefix(ln, want) {
			t.Fatalf("live %d = %q", i, ln)
		}
	}
	d.send(proto.LinkAck{Type: proto.LinkAckType, Seq: 7})
	d.c.Close()
	waitDetached(t, l)
	emitN(l, 13, 3) // the gap

	d2, h2 := dialLink(t, l)
	if h2.Acked != 7 || h2.Seq != 15 || h2.First != 8 {
		t.Fatalf("second hello = %+v", h2)
	}
	d2.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: h2.Acked})
	seqs, texts, other := d2.replay()
	wantTokens(t, texts, 8, 15)
	if len(other) != 0 || seqs[0] != 8 {
		t.Fatalf("seqs %v, other %v", seqs, other)
	}
}

// With no dund attached the ring keeps the newest events within its cap;
// the next resume is told what is gone (link_gap), then gets what is kept.
func TestLinkRingOverflowSaysGap(t *testing.T) {
	old := linkRingCap
	linkRingCap = 1000
	t.Cleanup(func() { linkRingCap = old })
	l := testLink(t)
	emitN(l, 1, 100) // ~100 bytes each, no dund
	d, h := dialLink(t, l)
	if h.First <= 1 || h.Seq != 100 {
		t.Fatalf("hello = %+v", h)
	}
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: 0})
	_, texts, other := d.replay()
	if len(other) != 1 {
		t.Fatalf("want one link_gap, got %v", other)
	}
	var g proto.LinkGap
	if err := json.Unmarshal([]byte(other[0]), &g); err != nil || g.Type != proto.LinkGapType || g.After != 0 || g.First != h.First {
		t.Fatalf("gap = %+v (%v)", g, err)
	}
	wantTokens(t, texts, int(h.First), 100)
}

// An adoption asks for the state too: the latest event of each state type
// at or before after, unnumbered, before the replay.
func TestLinkResumeSendsState(t *testing.T) {
	l := testLink(t)
	for _, p := range []any{&proto.TurnState{Phase: proto.PhaseIdle}, &proto.Token{Text: "t1"},
		&proto.TurnState{Phase: proto.PhaseWorking}, &proto.Token{Text: "t2"}, &proto.Jobs{}} {
		b, _ := json.Marshal(proto.NewEvent(p))
		_, _ = l.Write(append(b, '\n'))
	}
	l.ack(4)
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: 4, State: true})
	_, texts, other := d.replay()
	// turn_state (seq 3) is state at or before 4; jobs (5) is replayed.
	if strings.Join(other, ",") != "0 turn_state,5 jobs" || len(texts) != 0 {
		t.Fatalf("other = %v, texts = %v", other, texts)
	}
}

// One dund at a time: a second dialer, with the token, is refused.
func TestLinkRefusesASecondDialer(t *testing.T) {
	l := testLink(t)
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	d2, _ := dialLink(t, l)
	d2.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	if ln := d2.line(); ln != proto.LinkBusyLine {
		t.Fatalf("second dialer got %q", ln)
	}
}

// A dialer without the token (another process of this user, a tool call)
// gets nothing in and does not hold the link: the next dund attaches, and
// the orphan clock runs on meanwhile.
func TestLinkRefusesADialerWithoutTheToken(t *testing.T) {
	old := linkOrphanWait
	linkOrphanWait = 300 * time.Millisecond
	t.Cleanup(func() { linkOrphanWait = old })
	l := testLink(t)
	bad, _ := dialLink(t, l)
	bad.send(proto.LinkResume{Type: proto.LinkResumeType, Token: strings.Repeat("0", 64)})
	_ = bad.c.SetReadDeadline(testwait.Deadline(t))
	if bad.sc.Scan() {
		t.Fatalf("a wrong token got %q", bad.sc.Text())
	}
	if l.connected() {
		t.Fatal("a wrong token claimed the link")
	}
	// Held open without a resume: still not claimed, and the orphan stop
	// comes all the same.
	idle, _ := dialLink(t, l)
	defer idle.c.Close()
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(l.in)
		sc.Scan()
		got <- sc.Text()
	}()
	select {
	case ln := <-got:
		if ln != `{"type":"stop"}` {
			t.Fatalf("input = %q", ln)
		}
	case <-testwait.After(t):
		t.Fatal("an unauthenticated dialer held off the orphan stop")
	}
}

// A dund runs on this home and does not attach (one that does not adopt):
// the engine stops soon, not after the orphan wait.
func TestLinkStopsWhenARunningDundDoesNotAttach(t *testing.T) {
	old := linkForeignWait
	linkForeignWait = 100 * time.Millisecond
	t.Cleanup(func() { linkForeignWait = old })
	l, err := listenLink(linkDir(t), func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(l.in)
		sc.Scan()
		got <- sc.Text()
	}()
	select {
	case ln := <-got:
		if ln != `{"type":"stop"}` {
			t.Fatalf("input = %q", ln)
		}
	case <-testwait.After(t):
		t.Fatal("no stop")
	}
}

// Commands reach the engine's input; acks do not.
func TestLinkCommandsReachTheInput(t *testing.T) {
	l := testLink(t)
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	d.send(proto.LinkAck{Type: proto.LinkAckType, Seq: 0})
	if _, err := d.c.Write([]byte(`{"type":"user","content":"hi"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(l.in)
	for sc.Scan() && sc.Text() == linkAttachLine {
	}
	if sc.Text() != `{"type":"user","content":"hi"}` {
		t.Fatalf("input = %q", sc.Text())
	}
}

// No dund for linkOrphanWait: the engine is told to stop.
func TestLinkOrphanStops(t *testing.T) {
	old := linkOrphanWait
	linkOrphanWait = 50 * time.Millisecond
	t.Cleanup(func() { linkOrphanWait = old })
	l := testLink(t)
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(l.in)
		sc.Scan()
		got <- sc.Text()
	}()
	select {
	case ln := <-got:
		if ln != `{"type":"stop"}` {
			t.Fatalf("input = %q", ln)
		}
	case <-testwait.After(t):
		t.Fatal("no stop")
	}
}

// Close sends what is left and removes the socket and the entry; the entry
// names the session once it is set.
func TestLinkCloseFlushesAndCleansUp(t *testing.T) {
	l := testLink(t)
	l.setSession("s1")
	b, err := os.ReadFile(l.infoPath)
	if err != nil {
		t.Fatal(err)
	}
	var info proto.EngineInfo
	if json.Unmarshal(b, &info) != nil || info.Session != "s1" || info.Pid != os.Getpid() || info.Sock != l.sock || len(info.Token) != 64 {
		t.Fatalf("info = %s", b)
	}
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	emitN(l, 1, 3)
	// A partial line at exit is written too.
	_, _ = l.Write([]byte(`{"v":1,"type":"done"}`))
	l.Close()
	var lines []string
	_ = d.c.SetReadDeadline(testwait.Deadline(t))
	for d.sc.Scan() {
		lines = append(lines, d.sc.Text())
	}
	if len(lines) != 4 || !strings.HasPrefix(lines[3], "4 ") {
		t.Fatalf("lines = %q", lines)
	}
	for _, p := range []string{l.sock, l.infoPath} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still there", p)
		}
	}
	if _, err := l.in.Read(make([]byte, 1)); err == nil || err == io.EOF {
		t.Errorf("input read after close: %v", err)
	}
}

// A writeLive write error with frames still unsent must not kill the
// connection: closing c ends serve's Scan, release clears conn, and
// Close exits with the frames unsent. writeLive waits on cond and
// retries, so Close still gets the lines. Fails if writeLive closes
// c on the injected error.
func TestLinkCloseRetriesWriteLiveAfterWriteError(t *testing.T) {
	l := testLink(t)
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	linkFailWriteLiveOnce.Store(true)
	t.Cleanup(func() { linkFailWriteLiveOnce.Store(false) })
	emitN(l, 1, 3)
	// A partial line at exit is written too.
	_, _ = l.Write([]byte(`{"v":1,"type":"done"}`))
	l.Close()
	var lines []string
	_ = d.c.SetReadDeadline(testwait.Deadline(t))
	for d.sc.Scan() {
		lines = append(lines, d.sc.Text())
	}
	if len(lines) != 4 || !strings.HasPrefix(lines[3], "4 ") {
		t.Fatalf("lines = %q", lines)
	}
}

// A dialer attached and slow: the writer waits instead of dropping.
func TestLinkBackpressureWhileAttached(t *testing.T) {
	old := linkRingCap
	linkRingCap = 1000
	t.Cleanup(func() { linkRingCap = old })
	l := testLink(t)
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	done := make(chan struct{})
	go func() {
		emitN(l, 1, 50)
		close(done)
	}()
	var texts []string
	for len(texts) < 50 {
		ln := d.line()
		n, ev, _ := strings.Cut(ln, " ")
		var e proto.Event
		_ = json.Unmarshal([]byte(ev), &e)
		texts = append(texts, e.Payload.(*proto.Token).Text)
		if len(texts)%5 == 0 {
			seq, _ := strconv.ParseUint(n, 10, 64)
			d.send(proto.LinkAck{Type: proto.LinkAckType, Seq: seq})
		}
	}
	<-done
	wantTokens(t, texts, 1, 50)
}

func waitAcked(t *testing.T, l *engineLink, seq uint64) {
	t.Helper()
	var a uint64
	if !testwait.Eventually(t, func() bool {
		l.mu.Lock()
		a = l.acked
		l.mu.Unlock()
		return a >= seq
	}) {
		t.Fatalf("acked %d, want %d", a, seq)
	}
}

// stateReplay reads a replay to link_live: its unnumbered state lines
// (type, or type:phase for turn_state), numbered events (seq type) and
// link frames, in order.
func (d *linkDialer) stateReplay() []string {
	d.t.Helper()
	var got []string
	for {
		ln := d.line()
		switch {
		case ln == proto.LinkLiveLine:
			return got
		case ln == proto.LinkOkLine:
			continue
		case strings.HasPrefix(ln, `{"type":"link_gap"`):
			got = append(got, "gap")
			continue
		}
		n, ev, _ := strings.Cut(ln, " ")
		var e proto.Event
		_ = json.Unmarshal([]byte(ev), &e)
		s := n + " " + e.Type
		if ts, ok := e.Payload.(*proto.TurnState); ok {
			s += ":" + string(ts.Phase)
		}
		got = append(got, s)
	}
}

// A new dund that dials while the old one is still attached reads a hello
// whose acked is the old dund's last ack so far. When the old dund then
// takes more and lets go (its exact ack, finishDetach) before the new one
// resumes after that hello's acked, the resume is still whole: no gap, and
// the state the old dund took after that hello comes in the state replay
// (i_1m7x9q7pka36wnacsv683b). The engine moving at /upgrade now, and the
// clients' state after a dund restart, rest on it.
func TestLinkResumeAfterAnOverlappingDetachKeepsState(t *testing.T) {
	l := testLink(t)
	write := func(p any) {
		b, _ := json.Marshal(proto.NewEvent(p))
		_, _ = l.Write(append(b, '\n'))
	}
	d1, _ := dialLink(t, l)
	d1.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d1.replay()
	write(&proto.TurnState{Phase: proto.PhaseIdle}) // 1
	write(&proto.Token{Text: "t1"})                 // 2
	d1.line()
	d1.line()
	d1.send(proto.LinkAck{Type: proto.LinkAckType, Seq: 2})
	waitAcked(t, l, 2)

	d2, h2 := dialLink(t, l) // the new dund dials; the old is attached
	if h2.Acked != 2 {
		t.Fatalf("hello = %+v", h2)
	}
	write(&proto.TurnState{Phase: proto.PhaseWorking}) // 3
	write(&proto.Jobs{})                               // 4
	write(&proto.Token{Text: "t2"})                    // 5
	for range 3 {
		d1.line()
	}
	d1.send(proto.LinkAck{Type: proto.LinkAckType, Seq: 5})
	waitAcked(t, l, 5)
	d1.c.Close()
	waitDetached(t, l)
	write(&proto.Token{Text: "t3"}) // 6: after the old dund let go

	d2.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: h2.Acked, State: true})
	got := strings.Join(d2.stateReplay(), ",")
	if want := "0 turn_state:working,0 jobs,6 token"; got != want {
		t.Fatalf("replay = %q, want %q", got, want)
	}
}

// The other order: the new dund resumes while the old one is still
// attached. It is told busy, and its next dial reads a hello after the old
// dund's detach (Adoption.Accept), whose resume is whole.
func TestLinkBusyThenResumeAfterTheDetachKeepsState(t *testing.T) {
	l := testLink(t)
	b, _ := json.Marshal(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	d1, _ := dialLink(t, l)
	d1.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d1.replay()
	_, _ = l.Write(append(b, '\n')) // 1
	d1.line()
	d2, h2 := dialLink(t, l)
	d2.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: h2.Acked, State: true})
	if ln := d2.line(); ln != proto.LinkBusyLine {
		t.Fatalf("while attached: %q", ln)
	}
	d1.send(proto.LinkAck{Type: proto.LinkAckType, Seq: 1})
	waitAcked(t, l, 1)
	d1.c.Close()
	waitDetached(t, l)
	d3, h3 := dialLink(t, l)
	d3.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, After: h3.Acked, State: true})
	if got := strings.Join(d3.stateReplay(), ","); got != "0 turn_state:working" {
		t.Fatalf("replay = %q", got)
	}
}

// State events the ring dropped with no dund attached (a gap) still come
// in the state replay: the gap resends the conversation, not the state.
func TestLinkGapStillSendsDroppedState(t *testing.T) {
	old := linkRingCap
	linkRingCap = 1000
	t.Cleanup(func() { linkRingCap = old })
	l := testLink(t)
	b, _ := json.Marshal(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	_, _ = l.Write(append(b, '\n')) // 1
	emitN(l, 1, 100)                // the ring drops seq 1
	d, h := dialLink(t, l)
	if h.First <= 2 {
		t.Fatalf("hello = %+v", h)
	}
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType, State: true})
	got := d.stateReplay()
	if len(got) < 3 || got[0] != "gap" || got[1] != "0 turn_state:working" {
		t.Fatalf("replay = %q", got[:min(len(got), 3)])
	}
}

// A dund's attach turns pull off in the order of the commands: after
// every line the connection before it sent (a NextOn from a dund that
// has gone, read late), before any of the new one's. A stale NextOn so
// leaves the engine on push with a dund that may never answer a Next.
func TestLinkAttachTurnsPullOffAfterTheOldConnsLines(t *testing.T) {
	l := testLink(t)
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(l.in)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	d, _ := dialLink(t, l)
	d.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d.replay()
	on := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextOn})
	d.send(on)
	d.c.Close()
	waitDetached(t, l)
	d2, _ := dialLink(t, l)
	d2.send(proto.LinkResume{Token: l.token, Type: proto.LinkResumeType})
	d2.replay()
	var got []string
	for len(got) < 3 {
		select {
		case ln := <-lines:
			got = append(got, ln)
		case <-testwait.After(t):
			t.Fatalf("the engine's input: %q; want the two attaches and the NextOn between them", got)
		}
	}
	if got[0] != linkAttachLine || !strings.Contains(got[1], `"on"`) || got[2] != linkAttachLine {
		t.Fatalf("the engine's input: %q; want attach, NextOn, attach", got)
	}
}
