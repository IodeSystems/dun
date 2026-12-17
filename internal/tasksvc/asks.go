package tasksvc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The durable ask store (docs/sessions.md "Asks on plan steps"): each open
// ask, keyed by session and step, kept in State (AsksState). It outlives
// the agent (an idle one is stopped; the host restarts), so the person
// answers when they can. An ask lives while its step is blocked: closed,
// dropped or unblocked, it goes (StillOpen), and a forgotten session's asks
// go with it. A budget ask (Budget) lives while its plan is paused for it.
//
// The answer goes to the session the way the host delivers its own words
// (Writer): first the control plan-answer, which records it in the step's
// body and unblocks the step (plansvc.Service.Answer on the engine's
// side), then the message that tells the model ("[plan ask] step 5 …: you
// chose …").
//
// The discussion of an ask (its fork) is the owner's conversation at the
// ask, continued in a working copy: this package keeps the data (the
// transcript as it was, the working copy, its revisions); the fork's
// session is the host's to create.

// ErrNoAsk: the ask was answered or cancelled already.
var ErrNoAsk = errors.New("no such ask: it was answered, or its step is no longer blocked on you")

// AsksState is the asks' index's name in State.
const AsksState = "plan-asks.json"

// Rec is a kept ask and whose it is (the principal). RevHash is the
// working copy's material as last seen (Shown counts a change as a
// revision).
type Rec struct {
	Owner   string `json:"owner"`
	RevHash string `json:"rev_hash,omitempty"`
	proto.StepAsk
}

type askFile struct {
	Next int   `json:"next"`
	Asks []Rec `json:"asks"`
}

// Asks keeps the open asks.
type Asks struct {
	st  State
	dir string
	// PrincipalOf is whose plan id is, for KeepAsk (nil: "").
	PrincipalOf func(plan string) string
	// Prefix starts each ask's id ("" is "pa"): a host whose asks are
	// listed beside another's gives its own, so the ids do not meet
	// (dun-acp's are "pag1", dund's "pa1").
	Prefix string

	mu   sync.Mutex
	next int
	asks []Rec
}

var (
	_ Approver          = (*Asks)(nil)
	_ plansvc.AskKeeper = (*Asks)(nil)
)

// OpenAsks reads the asks kept in st; dir holds their files (the owner's
// conversation at each ask, the working copies). An index that does not
// read is kept aside (.bad) and the store starts empty: an ask is the
// person's to answer, not the host's to stop starting for.
func OpenAsks(st State, dir string) *Asks {
	a := &Asks{st: st, dir: dir}
	b, err := st.ReadState(AsksState)
	if err != nil || len(b) == 0 {
		return a
	}
	var f askFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("tasks: plan asks: %s: %v (kept as %s.bad)", AsksState, err, AsksState)
		_ = st.WriteState(AsksState+".bad", b)
		_ = st.WriteState(AsksState, nil)
		return a
	}
	a.next, a.asks = f.Next, f.Asks
	return a
}

// Dir is where the asks' files are.
func (a *Asks) Dir() string { return a.dir }

// Transcript is where the owner's conversation at ask id is kept.
func (a *Asks) Transcript(id string) string {
	return filepath.Join(a.dir, "asks", id+".transcript.jsonl")
}

// WorkDir is ask id's working copy.
func (a *Asks) WorkDir(id string) string { return filepath.Join(a.dir, "asks", id) }

func (a *Asks) saveLocked() {
	b, err := json.MarshalIndent(askFile{Next: a.next, Asks: a.asks}, "", "  ")
	if err == nil {
		err = a.st.WriteState(AsksState, b)
	}
	if err != nil {
		log.Printf("tasks: plan asks: %v", err)
	}
}

// Put keeps ask for owner, replacing an open one on the same step; the
// ask with its id.
func (a *Asks) Put(owner string, ask proto.StepAsk) proto.StepAsk {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	prefix := a.Prefix
	if prefix == "" {
		prefix = "pa"
	}
	ask.ID = prefix + strconv.Itoa(a.next)
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool { return r.Session == ask.Session && r.Step == ask.Step })
	a.asks = append(a.asks, Rec{Owner: owner, StepAsk: ask})
	a.saveLocked()
	return ask
}

// AskPerson is Put: the Approver.
func (a *Asks) AskPerson(principal string, ask proto.StepAsk) proto.StepAsk {
	return a.Put(principal, ask)
}

// KeepAsk keeps an ask on a step of plan (a session): plansvc's
// AskKeeper, for a host whose plans are kept by plansvc.Service.
func (a *Asks) KeepAsk(_ context.Context, plan string, ask plansvc.Ask) (string, error) {
	owner := ""
	if a.PrincipalOf != nil {
		owner = a.PrincipalOf(plan)
	}
	ask.Session = plan
	if ask.At == "" {
		ask.At = time.Now().UTC().Format(time.RFC3339)
	}
	return a.Put(owner, ask).ID, nil
}

// Take removes and returns owner's ask id.
func (a *Asks) Take(owner, id string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.asks, func(r Rec) bool { return r.ID == id && r.Owner == owner })
	if i < 0 {
		return Rec{}, false
	}
	r := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	a.saveLocked()
	return r, true
}

// Restore puts back an ask taken for an answer that did not reach its
// session, unless a newer one took its step meanwhile.
func (a *Asks) Restore(r Rec) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.asks, func(x Rec) bool { return x.Session == r.Session && x.Step == r.Step }) {
		return
	}
	a.asks = append(a.asks, r)
	a.saveLocked()
}

// Drop removes every ask gone says is gone, and its kept conversation;
// whether any went.
func (a *Asks) Drop(gone func(Rec) bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.asks)
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool {
		if !gone(r) {
			return false
		}
		_ = os.Remove(a.Transcript(r.ID))
		return true
	})
	if len(a.asks) == n {
		return false
	}
	a.saveLocked()
	return true
}

// DropSession removes a forgotten session's asks.
func (a *Asks) DropSession(id string) { a.Drop(func(r Rec) bool { return r.Session == id }) }

// Update changes ask id with f, and saves.
func (a *Asks) Update(id string, f func(r *Rec)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.asks {
		if a.asks[i].ID == id {
			f(&a.asks[i])
			a.saveLocked()
			return
		}
	}
}

// All is every kept ask.
func (a *Asks) All() []Rec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asks)
}

// Get is owner's ask id.
func (a *Asks) Get(owner, id string) (Rec, bool) {
	for _, r := range a.All() {
		if r.ID == id && r.Owner == owner {
			return r, true
		}
	}
	return Rec{}, false
}

// OfFork is the ask whose discussion is session fork, of owner.
func (a *Asks) OfFork(owner, fork string) (Rec, bool) {
	for _, r := range a.All() {
		if r.Fork == fork && r.Owner == owner {
			return r, true
		}
	}
	return Rec{}, false
}

// PlanView is a session's plan as the asks see it: Known, the session
// exists; Mine, it is the listing principal's (another's is left alone);
// Graph its plan (nil: none); Paused its Budget.Paused.
type PlanView struct {
	Known, Mine bool
	Graph       *taskgraph.Graph
	Paused      string
}

// StillOpen is whether ask r still waits on the person, its session's
// plan as v: its session known; a budget ask while its plan is paused for
// it; any other while its step is blocked.
func StillOpen(r Rec, v PlanView) bool {
	switch {
	case !v.Known:
		return false
	case !v.Mine:
		return true
	case r.Budget:
		return v.Paused == PausedBudget
	case v.Graph == nil:
		return false
	}
	n := v.Graph.Get(r.Step)
	return n != nil && n.Status == taskgraph.Blocked
}

// Engine is an ask as the engine makes it (the peer op plan_ask),
// checked and made ready to keep: its files under the session's roots.
func Engine(ask *proto.StepAsk, session string, roots []string, at time.Time) (proto.StepAsk, error) {
	if ask == nil {
		return proto.StepAsk{}, errors.New("plan_ask: no ask")
	}
	if strings.TrimSpace(ask.Step) == "" || strings.TrimSpace(ask.Question) == "" {
		return proto.StepAsk{}, errors.New("plan_ask: a step and a question")
	}
	a := *ask
	a.Session, a.At = session, at.UTC().Format(time.RFC3339)
	a.Roots = roots
	if a.Doc != "" && !Under(a.Roots, a.Doc) {
		return proto.StepAsk{}, fmt.Errorf("plan_ask: the document %s is outside the session's folder and plan dir", a.Doc)
	}
	for _, p := range a.Picks {
		if !Under(a.Roots, p) {
			return proto.StepAsk{}, fmt.Errorf("plan_ask: the image %s is outside the session's folder and plan dir", p)
		}
	}
	a.Fork, a.Work, a.Rev, a.Original, a.OriginalPicks, a.Budget = "", "", 0, "", nil, false
	return a, nil
}

// KeepTranscript keeps the owner's conversation (file) at ask id: its
// discussion is forked from there, however the owner's transcript changes
// after (a recap rewrites it).
func (a *Asks) KeepTranscript(id, file string) {
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.Transcript(id)), 0o700); err == nil {
		_ = os.WriteFile(a.Transcript(id), b, 0o600)
	}
}

// Roots are where a session's ask files may be (its folder and its plan
// dir, as the host knows them), each with its links resolved.
func Roots(dirs ...string) []string {
	var out []string
	for _, r := range dirs {
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

// Under: p is in one of roots.
func Under(roots []string, p string) bool {
	for _, r := range roots {
		if rel, err := filepath.Rel(r, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// ── the working copy and its revisions ────────────────────────────────

// Material is what the person is shown now: the document's text and the
// images, the working copy's once the ask has one (its fork), and the
// hash of it.
type Material struct {
	Text  string
	Picks []string
	Hash  string
}

// MaterialOf is r's material now.
func MaterialOf(r Rec) Material {
	if r.Work == "" {
		return Material{Text: r.DocText, Picks: r.Picks}
	}
	m := Material{}
	h := sha256.New()
	if r.Doc != "" {
		if b, err := os.ReadFile(filepath.Join(r.Work, filepath.Base(r.Doc))); err == nil && len(b) <= plansvc.AskDocMax {
			m.Text = string(b)
		}
		h.Write([]byte(m.Text))
	}
	if r.Kind == proto.AskChoose {
		m.Picks = WorkImages(r.Work)
		for _, p := range m.Picks {
			b, _ := os.ReadFile(p)
			h.Write([]byte(filepath.Base(p) + "\x00"))
			h.Write(b)
		}
	}
	m.Hash = hex.EncodeToString(h.Sum(nil))
	return m
}

// WorkImages are the images in a working copy, by name: the variants.
func WorkImages(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if imageFile(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func imageFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	return strings.HasPrefix(http.DetectContentType(head), "image/") ||
		strings.EqualFold(filepath.Ext(p), ".svg") && strings.Contains(strings.ToLower(string(head)), "<svg")
}

// Shown is r as the clients see it: its material now, counted as a
// revision when it changed since last seen.
func (a *Asks) Shown(r Rec) proto.StepAsk {
	s := r.StepAsk
	if r.Work == "" {
		return s
	}
	m := MaterialOf(r)
	if m.Hash != r.RevHash {
		a.Update(r.ID, func(x *Rec) { x.RevHash, x.Rev = m.Hash, x.Rev+1 })
		s.Rev = r.Rev + 1
	}
	s.Roots = append(slices.Clone(s.Roots), r.Work)
	if s.Rev > 0 {
		s.Original = r.DocText
		for _, p := range r.Picks {
			s.OriginalPicks = append(s.OriginalPicks, filepath.Base(p))
		}
		s.DocText, s.Picks = m.Text, m.Picks
	}
	return s
}

// ── the discussion's data: a fork of the owner at the ask ─────────────

// Forkable refuses a fork of an ask that has no discussion.
func Forkable(r Rec) error {
	if r.Budget {
		return errors.New("a budget ask has no discussion: it is dun's, about the plan's spend")
	}
	return nil
}

// Forked records that ask id's discussion is session fork, working in
// work: its material as it starts is the revision seen.
func (a *Asks) Forked(id, fork, work string) {
	r, _ := a.byID(id)
	m := MaterialOf(Rec{StepAsk: proto.StepAsk{Work: work, Doc: r.Doc, Kind: r.Kind}})
	a.Update(id, func(x *Rec) { x.Fork, x.Work, x.RevHash = fork, work, m.Hash })
}

func (a *Asks) byID(id string) (Rec, bool) {
	for _, r := range a.All() {
		if r.ID == id {
			return r, true
		}
	}
	return Rec{}, false
}

// WorkCopy makes the ask's working copy in work: the document as asked,
// and the images (a name taken twice gets its number in front).
func WorkCopy(r Rec, work string) error {
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	if r.Doc != "" {
		dst := filepath.Join(work, filepath.Base(r.Doc))
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(dst, []byte(r.DocText), 0o600); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	for i, p := range r.Picks {
		name := filepath.Base(p)
		if seen[name] {
			name = strconv.Itoa(i+1) + "-" + name
		}
		seen[name] = true
		dst := filepath.Join(work, name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// ForkTranscript writes to dst the owner's transcript as it was at the
// ask (src, whole lines), each call left without a result (the plan ask's
// own bash call) given one, and the fork's brief as a notification last.
// AskForkTag tags the brief an ask's fork starts from: the fork point. A
// client replaying the fork shows what follows it, the owner's
// conversation before it behind one line (acp.replayItems sends it as a
// session_info_update with _meta "dun/forkPoint").
const AskForkTag = "askfork"

func ForkTranscript(src, dst, brief string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[:i+1]
	} else {
		b = nil
	}
	open := map[string]agent.Entry{}
	var order []string
	for _, line := range bytes.Split(b, []byte("\n")) {
		var e agent.Entry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Kind {
		case agent.KindToolCall:
			if e.ToolCallID != "" {
				open[e.ToolCallID] = e
				order = append(order, e.ToolCallID)
			}
		case agent.KindToolResult:
			delete(open, e.ToolCallID)
		}
	}
	out := bytes.NewBuffer(slices.Clone(b))
	now := time.Now().UnixNano()
	add := func(e agent.Entry) {
		e.CreatedAt = now
		line, _ := json.Marshal(e)
		out.Write(append(line, '\n'))
	}
	for _, id := range order {
		if c, ok := open[id]; ok {
			add(agent.Entry{ID: "askfork-" + id, Kind: agent.KindToolResult, ToolCallID: id, ToolName: c.ToolName,
				Content: "The ask was made here, and the person now has it. This conversation is forked from this point to discuss it."})
		}
	}
	add(agent.Entry{ID: "askfork-brief", Kind: agent.KindNotification, Tag: AskForkTag, Content: brief})
	return os.WriteFile(dst, out.Bytes(), 0o600)
}

// ── the answer ─────────────────────────────────────────────────────────

// AnswerWords is what the person said, as the owner is told it ("you
// chose \"B\""), or why the answer does not fit the ask. a is the ask as
// shown: a revised one is named by its revision.
func AnswerWords(a proto.StepAsk, p proto.PlanAnswer) (string, error) {
	note := strings.TrimSpace(p.Note)
	with := func(s string) string {
		if note == "" {
			return s
		}
		return s + ", and wrote: " + note
	}
	doc := filepath.Base(a.Doc)
	if a.Rev > 0 {
		doc = fmt.Sprintf("revision %d of %s", a.Rev, doc)
	}
	if Rejected(p) {
		what := "it"
		switch a.Kind {
		case proto.AskApprove:
			what = doc
		case proto.AskOutbox:
			what = "the outbox item for " + outboxTo(a)
		}
		if note == "" {
			return RejectedWords + what + ", with no reason", nil
		}
		return RejectedWords + what + ": " + note, nil
	}
	switch a.Kind {
	case proto.AskAnswer:
		choice := strings.TrimSpace(p.Choice)
		switch {
		case choice != "" && !slices.ContainsFunc(a.Options, func(o proto.StepAskOption) bool { return o.Label == choice }):
			return "", fmt.Errorf("%q is not one of the options", choice)
		case choice != "":
			return with(fmt.Sprintf("you chose %q", choice)), nil
		case note != "":
			return "you answered in your own words (none of your options): " + note, nil
		}
		return "", errors.New("pick an option, or write your answer")
	case proto.AskApprove:
		if p.Approve == nil {
			return "", errors.New("approve, or reject (a reason is optional)")
		}
		if note != "" {
			return ApprovedWords + doc + ", with a note: " + note, nil
		}
		return ApprovedWords + doc, nil
	case proto.AskChoose:
		if p.Pick == nil || *p.Pick < 0 || *p.Pick >= len(a.Picks) {
			return "", errors.New("pick one of the images")
		}
		i := *p.Pick
		rev := ""
		if a.Rev > 0 {
			rev = fmt.Sprintf(" (revision %d)", a.Rev)
		}
		return with(fmt.Sprintf("you chose image %d of %d%s, %s", i+1, len(a.Picks), rev, filepath.Base(a.Picks[i]))), nil
	case proto.AskOutbox:
		if p.Approve == nil || !*p.Approve {
			return "", errors.New("approve and send, reject (a reason is optional), or discuss it")
		}
		if strings.TrimSpace(p.Item) == "" {
			return "", errors.New("an outbox item is approved where its publish gate is (the desk, through dun-acp): nothing else can give the publishing call its id")
		}
		what := ApprovedWords + "outbox item " + p.Item + " for " + outboxTo(a)
		if a.Outbox != nil && a.Outbox.Mode == "draft" {
			what += ", the draft " + a.Outbox.Link + " at version " + a.Outbox.Version
		} else if p.Rev > 0 {
			what += fmt.Sprintf(", revision %d of its text (the person's edit)", p.Rev)
		}
		if note != "" {
			what += ", with a note: " + note
		}
		return what, nil
	case proto.AskClarify:
		if who := strings.TrimSpace(p.Ask); who != "" {
			if note != "" {
				return fmt.Sprintf("you want %s asked, in your words: %s", who, note), nil
			}
			return fmt.Sprintf("you want %s asked", who), nil
		}
		theirs := ""
		if a.Decides != "" && a.Decides != "you" {
			theirs = fmt.Sprintf(" (the call was %s's, you judged: you decided it yourself)", a.Decides)
		}
		choice := strings.TrimSpace(p.Choice)
		switch {
		case choice != "" && !slices.ContainsFunc(a.Options, func(o proto.StepAskOption) bool { return o.Label == choice }):
			return "", fmt.Errorf("%q is not one of the readings", choice)
		case choice != "":
			return with(fmt.Sprintf("you chose the reading %q", choice)) + theirs, nil
		case note != "":
			return "you decided in your own words (none of the readings): " + note + theirs, nil
		}
		return "", errors.New("pick a reading, write your own, or ask the requester or someone else")
	}
	if note == "" {
		return "", errors.New("write your answer")
	}
	return "you answered: " + note, nil
}

// Rejected: answer p rejects the ask (Reject, or an approve's false).
func Rejected(p proto.PlanAnswer) bool { return p.Reject || p.Approve != nil && !*p.Approve }

// outboxTo is where an outbox ask's item goes, in words.
func outboxTo(a proto.StepAsk) string {
	if a.Outbox == nil || a.Outbox.To == "" {
		return "its destination"
	}
	return a.Outbox.To
}

// ApprovedWords start an approval's words: a task's ratchet reads them in
// the step's body (Ratchet).
const ApprovedWords = "you approved "

// RejectedWords start a rejection's.
const RejectedWords = "you rejected "

// OutboxArg is the argument a publishing call carries the approved item's
// id in; the gateway takes it out before the call goes on (acpgw
// outbox.go).
const OutboxArg = "_outbox"

// AnswerCopy puts the version answered into the owner's plan dir
// (answers/<ask>-r<rev>-<name>), and says where; for an approved document
// its text goes in the message too (at most 16 KiB), so the owner uses it
// as given.
func AnswerCopy(a proto.StepAsk, planDir string, p proto.PlanAnswer) (where, extra string) {
	if Rejected(p) {
		return "", ""
	}
	var src string
	switch {
	case a.Kind == proto.AskApprove && a.Doc != "":
		src = filepath.Join(a.Work, filepath.Base(a.Doc))
	case a.Kind == proto.AskChoose && p.Pick != nil && *p.Pick < len(a.Picks):
		src = a.Picks[*p.Pick]
	default:
		return "", ""
	}
	dir := filepath.Join(planDir, "answers")
	dst := filepath.Join(dir, fmt.Sprintf("%s-r%d-%s", a.ID, a.Rev, filepath.Base(src)))
	b, _ := os.ReadFile(src)
	if a.Kind == proto.AskApprove {
		b = []byte(a.DocText) // the text shown: as asked, or the working copy's now
	}
	if err := os.MkdirAll(dir, 0o700); err != nil || os.WriteFile(dst, b, 0o600) != nil {
		return "", ""
	}
	where = "the version answered: " + dst
	if a.Kind == proto.AskApprove && len(b) <= 16<<10 {
		extra = "\n\nThe text as the person saw it:\n\n" + string(b)
	}
	return where, extra
}

// AnswerCommands are what an answer sends the owner: the control that
// records what (the answer's words) in the step's body and unblocks it,
// then the message that tells the model.
func AnswerCommands(r Rec, what, extra string, p proto.PlanAnswer) []proto.Command {
	c := proto.PlanAnswerCtl{Step: r.Step, Line: fmt.Sprintf("(asked %q): %s.", r.Question, what)}
	state := fmt.Sprintf("Step %s is unblocked ([ ] todo)", r.Step)
	next := "carry on with it."
	note := strings.TrimSpace(p.Note)
	switch {
	case Rejected(p) && note == "":
		next = "the person gave no reason: drop the step ([-] with reason:) or find another way."
	case Rejected(p) && r.Kind == proto.AskOutbox:
		next = "revise the item as asked (its text, or the draft and its new version), then block the step again ([!] blocked by: you): it comes back as a new outbox item."
	case Rejected(p):
		next = "revise it as asked, then block the step again with the ask, for the new version."
	case r.Kind == proto.AskOutbox:
		next = fmt.Sprintf("publish exactly what was approved, once: the publishing tool's call carries the argument %s: %q, and is refused without it or with anything else. "+
			"Then close the step.", OutboxArg, p.Item)
		if r.Outbox != nil && r.Outbox.Mode == "draft" {
			next += fmt.Sprintf(" The draft must still be at version %s: a newer one is a new item.", r.Outbox.Version)
		} else if p.Text != "" {
			extra += "\n\nThe text as approved, to send word for word:\n\n" + p.Text
		}
	case r.Kind == proto.AskClarify && strings.TrimSpace(p.Ask) != "":
		who := strings.TrimSpace(p.Ask)
		c.BlockedBy, c.ReadyWhen = who, who+" answers the question"
		state = fmt.Sprintf("Step %s stays blocked, by %s", r.Step, who)
		next = fmt.Sprintf("ask them through the outbox: a new step, [!] blocked by: you, outbox: text, to: (where %s will read it), in reply to: (the request), why:, "+
			"and the question as its text%s. Their reply unblocks this step; read it, and ask again if it is still ambiguous.", who, map[bool]string{true: " (the person's words)", false: ""}[note != ""])
	case r.Kind == proto.AskClarify && r.Decides != "" && r.Decides != "you":
		next = fmt.Sprintf("carry on with it; say in the step's account that the person decided it themselves, though it was %s's call.", r.Decides)
	case r.Kind == proto.AskApprove || r.Kind == proto.AskChoose:
		next = "use the version given, as given, and carry on with it."
	}
	ctl, _ := json.Marshal(c)
	msg := fmt.Sprintf("[plan ask] step %s (%q): %s. %s: %s%s", r.Step, r.Question, what, state, next, extra)
	return []proto.Command{
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-answer", Action: string(ctl)}),
		proto.NewCommand("", &proto.User{Content: msg}),
	}
}

// AnswerTo is where an answer goes: the Writer that delivers it, the
// owner's plan dir (the version answered is copied there), a session's
// name for an error, and the ask's discussion told it is closed (nil:
// nothing told).
type AnswerTo struct {
	Writer   Writer
	PlanDir  func(session string) string
	Name     func(session string) string
	TellFork func(fork, text string)
}

// Answer delivers the person's answer to their ask p.ID, whose record is
// r (found, still open): the control and the message, through the
// Writer. The answer is on the version shown: with a working copy, its
// current revision, a copy of which goes into the owner's plan dir. The
// ask is gone once both went; when they could not, it is kept. Dry: what
// it would send, nothing sent.
func (a *Asks) Answer(principal string, r Rec, p proto.PlanAnswer, to AnswerTo) (proto.PlanAnswered, error) {
	shown := a.Shown(r)
	what, err := AnswerWords(shown, p)
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	if p.Dry {
		return proto.PlanAnswered{Sent: "step " + r.Step + ": " + what}, nil
	}
	r, ok := a.Take(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, ErrNoAsk // another answer took it
	}
	given, extra := "", ""
	if to.PlanDir != nil {
		given, extra = AnswerCopy(shown, to.PlanDir(r.Session), p)
	}
	if given != "" {
		what += " (" + given + ")"
	}
	if err := to.Writer.WriteCommands(r.Session, AnswerCommands(r, what, extra, p)...); err != nil {
		a.Restore(r)
		name := r.Session
		if to.Name != nil {
			if n := to.Name(r.Session); n != "" {
				name = n
			}
		}
		return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", name, err)
	}
	sent := "step " + r.Step + ": " + what
	_ = os.Remove(a.Transcript(r.ID)) // no fork is made of an answered ask
	if r.Fork != "" && to.TellFork != nil {
		to.TellFork(r.Fork, "[ask discussion] The ask is closed: "+sent+". This conversation stays open; nothing here answers it now, and dunctl plan answer says so.")
	}
	return proto.PlanAnswered{Sent: sent}, nil
}
