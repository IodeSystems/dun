package dund

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Listeners (dun msg --name, proto/msg.go): a name a client holds while it
// listens. A dund restart does not end one (Carl 2026-12-09, reversing the
// owner's in-memory rule of 2026-11-04): each box is a file in
// <dir>/mailboxes, with its token and the messages its listener has not
// acked; the next dund loads it, unheld, and the client takes it again
// (MsgListen's Token and After). A client that stops while dund runs ends
// its name, as before: the file goes.

// mailboxCap is how many messages wait for a listener that reads slowly, or
// is away across a restart; past it the oldest go, and the listener is told
// how many.
const mailboxCap = 200

// mailboxAge is how long a message waits: an older one is dropped unread.
const mailboxAge = 24 * time.Hour

// mailboxAway is how long a box a restart kept waits for its listener to
// take it again; then it ends, as if the listener had stopped.
const mailboxAway = time.Hour

// cliName is the sender of a message sent with no listener token.
const cliName = "cli"

type boxMsg struct {
	Seq  int64     `json:"seq"`
	From string    `json:"from"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// boxFile is a mailbox on disk.
type boxFile struct {
	Owner string   `json:"owner"`
	Name  string   `json:"name"`
	Token string   `json:"token"`
	Next  int64    `json:"next"` // the next message's seq
	Msgs  []boxMsg `json:"msgs,omitempty"`
}

type mailbox struct {
	owner, name, token string
	path               string

	mu   sync.Mutex
	next int64
	msgs []boxMsg // oldest first: unacked (ack), else not yet sent
	sent int64    // the last seq queued to the holder's connection
	ack  bool     // the holder acks (MsgAck)
	gone bool     // ended: its file is removed, not saved
	wake chan struct{}

	// Guarded by Service.mu: held while a connection listens; gen counts
	// the claims, so an old holder's Unlisten does not end a new one's.
	held bool
	gen  int
	away time.Time // unheld since (a restart)
}

func newMailbox(dir, owner, name, token string) *mailbox {
	sum := sha256.Sum256([]byte(owner + "\x00" + name))
	return &mailbox{owner: owner, name: name, token: token, next: 1,
		path: filepath.Join(dir, "mailboxes", hex.EncodeToString(sum[:12])+".json"),
		wake: make(chan struct{}, 1)}
}

func (b *mailbox) poke() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// saveLocked writes b's file; b.mu held. A box with no dir (a test's) is
// not saved.
func (b *mailbox) saveLocked() {
	if b.gone || b.path == "" {
		return
	}
	bs, err := json.Marshal(boxFile{Owner: b.owner, Name: b.name, Token: b.token, Next: b.next, Msgs: b.msgs})
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(b.path), 0o700); err == nil {
			err = writeFileAtomic(b.path, bs)
		}
	}
	if err != nil {
		log.Printf("dund: mailbox %s: %v", b.path, err)
	}
}

// end drops b and its file.
func (b *mailbox) end() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gone = true
	if b.path != "" {
		if err := os.Remove(b.path); err != nil && !os.IsNotExist(err) {
			log.Printf("dund: mailbox %s: %v", b.path, err)
		}
	}
}

// pruneLocked drops the messages older than mailboxAge, then the oldest past
// mailboxCap; it reports how many it dropped.
func (b *mailbox) pruneLocked(now time.Time) int {
	n := 0
	for len(b.msgs) > 0 && now.Sub(b.msgs[0].At) > mailboxAge {
		b.msgs = b.msgs[1:]
		n++
	}
	if over := len(b.msgs) - mailboxCap; over > 0 {
		b.msgs = b.msgs[over:]
		n += over
	}
	return n
}

// put queues a message, dropping the oldest when the box is full; it reports
// how many it dropped.
func (b *mailbox) put(m proto.MsgIn) int {
	b.mu.Lock()
	b.msgs = append(b.msgs, boxMsg{Seq: b.next, From: m.From, Text: m.Text, At: time.Now()})
	b.next++
	n := b.pruneLocked(time.Now())
	b.saveLocked()
	b.mu.Unlock()
	b.poke()
	return n
}

// take is the messages not yet sent to the holder. Without acks they are
// done with once taken.
func (b *mailbox) take() []proto.MsgIn {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []proto.MsgIn
	keep := b.msgs[:0]
	for _, m := range b.msgs {
		if m.Seq > b.sent {
			out = append(out, proto.MsgIn{From: m.From, Text: m.Text, Seq: m.Seq})
			b.sent = m.Seq
			if !b.ack {
				continue
			}
		}
		keep = append(keep, m)
	}
	if len(keep) != len(b.msgs) {
		b.msgs = keep
		b.saveLocked()
	}
	return out
}

// acked drops the messages up to seq.
func (b *mailbox) acked(seq int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := 0
	for i < len(b.msgs) && b.msgs[i].Seq <= seq {
		i++
	}
	if i > 0 {
		b.msgs = b.msgs[i:]
		b.saveLocked()
	}
}

// loadBoxes is the mailboxes a dund before this one kept, unheld since now.
func loadBoxes(dir string, now time.Time) map[[2]string]*mailbox {
	out := map[[2]string]*mailbox{}
	files, _ := filepath.Glob(filepath.Join(dir, "mailboxes", "*.json"))
	for _, p := range files {
		var f boxFile
		bs, err := os.ReadFile(p)
		if err == nil {
			err = json.Unmarshal(bs, &f)
		}
		if err != nil || f.Owner == "" || f.Name == "" || f.Token == "" {
			log.Printf("dund: mailbox %s: unreadable (%v); dropped", p, err)
			_ = os.Remove(p)
			continue
		}
		b := newMailbox(dir, f.Owner, f.Name, f.Token)
		b.path = p
		b.next, b.msgs, b.away = max(f.Next, 1), f.Msgs, now
		if b.pruneLocked(now) > 0 {
			b.saveLocked()
		}
		out[[2]string{f.Owner, f.Name}] = b
	}
	return out
}

// expireLocked ends the boxes a restart kept that no listener took back in
// mailboxAway. s.mu held.
func (s *Service) expireLocked(now time.Time) {
	for k, b := range s.boxes {
		if !b.held && !b.away.IsZero() && now.Sub(b.away) > mailboxAway {
			delete(s.boxes, k)
			b.end()
		}
	}
}

// Listen claims p.Name for principal, or takes back the box a restart kept
// under that name; gen is Unlisten's.
func (s *Service) Listen(principal string, p proto.MsgListen) (b *mailbox, gen int, resumed bool, err error) {
	name := strings.TrimSpace(p.Name)
	switch {
	case name == "":
		return nil, 0, false, errors.New("a listener needs a name")
	case name == cliName:
		return nil, 0, false, fmt.Errorf("%q is the name of messages sent with no token", cliName)
	case strings.ContainsAny(name, " \t\n>"):
		return nil, 0, false, errors.New("a listener's name has no spaces and no '>'")
	}
	for _, ps := range s.Peers(principal, "") {
		if ps.Name == name || ps.ID == name {
			return nil, 0, false, fmt.Errorf("name %s is in use: a live session", name)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boxes == nil {
		s.boxes = map[[2]string]*mailbox{}
	}
	s.expireLocked(time.Now())
	key := [2]string{principal, name}
	if b := s.boxes[key]; b != nil {
		if b.held {
			return nil, 0, false, fmt.Errorf("name %s is in use: another listener has it", name)
		}
		b.held, b.away = true, time.Time{}
		b.gen++
		b.mu.Lock()
		b.ack, b.sent = p.Ack, 0
		b.mu.Unlock()
		if p.Token == b.token && p.After > 0 {
			b.acked(p.After)
		}
		b.poke()
		return b, b.gen, true, nil
	}
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	b = newMailbox(s.dir, principal, name, hex.EncodeToString(tok))
	b.held, b.gen, b.ack = true, 1, p.Ack
	b.mu.Lock()
	b.saveLocked()
	b.mu.Unlock()
	s.boxes[key] = b
	return b, b.gen, false, nil
}

// Unlisten ends claim gen of b: its name is freed and its token stops
// working. While dund stops, b is kept, unheld, for the next dund.
func (s *Service) Unlisten(b *mailbox, gen int) {
	stopping := s.stopReason() != ""
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.gen != gen || !b.held {
		return
	}
	b.held = false
	if stopping || s.closing {
		b.away = time.Now()
		return
	}
	if s.boxes[[2]string{b.owner, b.name}] == b {
		delete(s.boxes, [2]string{b.owner, b.name})
	}
	b.end()
}

// MsgAck drops what principal's listener name has read, up to seq.
func (s *Service) MsgAck(principal string, p proto.MsgAck) {
	if b := s.box(principal, p.Name); b != nil {
		b.acked(p.Seq)
	}
}

func (s *Service) box(principal, name string) *mailbox {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(time.Now())
	return s.boxes[[2]string{principal, name}]
}

// Listeners is principal's listener names, sorted.
func (s *Service) Listeners(principal string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(time.Now())
	var out []string
	for k := range s.boxes {
		if k[0] == principal {
			out = append(out, k[1])
		}
	}
	slices.Sort(out)
	return out
}

// listenerRows are the listeners as dun_list rows.
func (s *Service) listenerRows(principal string) []proto.PeerSession {
	var out []proto.PeerSession
	for _, n := range s.Listeners(principal) {
		out = append(out, proto.PeerSession{ID: n, Name: n, State: "listener (dun msg)"})
	}
	return out
}

// deliverBox puts text from fromName in principal's listener to, if there
// is one; ok false means there is none. away: its listener has not come
// back since a restart; the message waits for it.
func (s *Service) deliverBox(principal, from, fromName, to, text string) (ok, away bool, err error) {
	b := s.box(principal, strings.TrimSpace(to))
	if b == nil {
		return false, false, nil
	}
	if !s.peerAllow(from, "msg:"+b.name, time.Now()) {
		return true, false, fmt.Errorf("rate limit: at most %d messages a minute to %s", peerRateMax, b.name)
	}
	if n := b.put(proto.MsgIn{From: fromName, Text: text}); n > 0 {
		b.put(proto.MsgIn{From: "dun", Text: fmt.Sprintf("%d older messages dropped: this listener read too slowly, or was away too long", n)})
	}
	s.mu.Lock()
	away = !b.held
	s.mu.Unlock()
	return true, away, nil
}

// MsgSend sends text to a session or a listener, as the listener token
// names, else as "cli". It returns what happened, in words.
func (s *Service) MsgSend(principal string, p proto.MsgSend) (proto.MsgSent, error) {
	to, text := strings.TrimSpace(p.To), p.Text
	if to == "" || strings.TrimSpace(text) == "" {
		return proto.MsgSent{}, errors.New("dun msg needs a name to send to and a message")
	}
	from, fromName := "msg:"+cliName, cliName
	if p.Token != "" {
		var b *mailbox
		s.mu.Lock()
		s.expireLocked(time.Now())
		for k, mb := range s.boxes {
			if k[0] == principal && mb.token == p.Token {
				b = mb
			}
		}
		s.mu.Unlock()
		if b == nil {
			return proto.MsgSent{}, errors.New("no listener has that token: it ended when its dun msg --name stopped")
		}
		from, fromName = "msg:"+b.name, b.name
	}
	if ok, away, err := s.deliverBox(principal, from, fromName, to, text); ok {
		if err != nil {
			return proto.MsgSent{}, err
		}
		if away {
			return proto.MsgSent{To: to, Detail: "listener, away since dund restarted: it waits for it"}, nil
		}
		return proto.MsgSent{To: to, Detail: "listener"}, nil
	}
	live := s.Peers(principal, "")
	var dst *proto.PeerSession
	var named []*proto.PeerSession
	for i := range live {
		if live[i].ID == to {
			dst = &live[i]
		}
		if live[i].Name == to {
			named = append(named, &live[i])
		}
	}
	if dst == nil && len(named) == 1 {
		dst = named[0]
	}
	if dst == nil {
		if len(named) > 1 {
			return proto.MsgSent{}, fmt.Errorf("%q names %d sessions — use one of: %s", to, len(named), candidates(named))
		}
		return proto.MsgSent{}, fmt.Errorf("no live session or listener %q (dun msg --who lists them)", to)
	}
	ses, err := s.Get(principal, dst.ID)
	if err != nil {
		return proto.MsgSent{}, err
	}
	if !s.peerAllow(from, dst.ID, time.Now()) {
		return proto.MsgSent{}, fmt.Errorf("rate limit: at most %d messages a minute to %s", peerRateMax, dst.Name)
	}
	if s.stopReason() != "" {
		return proto.MsgSent{}, errRestarting
	}
	wake := !p.NoWake
	busy := ses.busy()
	// Human: `dun msg` is a person at a shell; an upgrade does not hold its
	// wake (USER 2026-11-17).
	if err := ses.sendLoaded(proto.NewCommand("", &proto.PeerMsg{From: from, FromName: fromName, Text: text, Wake: wake, Human: true})); err != nil {
		return proto.MsgSent{}, fmt.Errorf("%s: %w", dst.Name, err)
	}
	detail := "idle, not woken"
	switch {
	case busy:
		detail = "busy: it reads the message in its turn"
	case wake:
		detail = "idle: woken"
	}
	return proto.MsgSent{To: dst.Name, Detail: detail}, nil
}
