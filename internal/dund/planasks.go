package dund

import (
	"bytes"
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

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Asks on plan steps, dund's half (harness/planask.go; docs/sessions.md
// "Asks on plan steps"). dund keeps each open ask, keyed by session and
// step, in <dir>/plan-asks.json: it outlives the engine (the reaper stops
// an idle one; dund restarts), so the person answers when they can. An ask
// lives while its step is blocked: closed, dropped or unblocked, it is
// dropped as dund lists (the step is read from the session's plan sidecar),
// and a forgotten session's asks go with it.
//
// The answer (plan_answer, from a client: the desk through its gateway)
// goes to the session the way a person's message does (session.send, which
// starts an engine asleep): first the control plan-answer, which records it
// in the step's body and unblocks the step, then the message that tells
// the model ("[plan ask] step 5 …: you chose …").

// errNoAsk: the ask was answered or cancelled already.
var errNoAsk = errors.New("no such ask: it was answered, or its step is no longer blocked on you")

// askRec is a kept ask and whose session it is. RevHash is the working
// copy's material as last seen (askShown counts a change as a revision).
// The owner's conversation at the ask is kept beside the store
// (askTranscript): its discussion is forked from there, however the
// owner's transcript changes after (a recap rewrites it).
type askRec struct {
	Owner   string `json:"owner"`
	RevHash string `json:"rev_hash,omitempty"`
	proto.StepAsk
}

// askTranscript is where the owner's conversation at ask id is kept.
func (s *Service) askTranscript(id string) string {
	return filepath.Join(s.dir, "asks", id+".transcript.jsonl")
}

type askFile struct {
	Next int      `json:"next"`
	Asks []askRec `json:"asks"`
}

// askStore keeps the open asks.
type askStore struct {
	mu   sync.Mutex
	path string
	next int
	asks []askRec
}

// loadAsks reads dir's asks; a file that does not read is kept aside and
// the store starts empty (an ask is the person's to answer, not dund's to
// stop starting for).
func loadAsks(dir string) *askStore {
	a := &askStore{path: filepath.Join(dir, "plan-asks.json")}
	b, err := os.ReadFile(a.path)
	if err != nil {
		return a
	}
	var f askFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("dund: plan asks: %s: %v (kept as %s.bad)", a.path, err, a.path)
		_ = os.Rename(a.path, a.path+".bad")
		return a
	}
	a.next, a.asks = f.Next, f.Asks
	return a
}

// saveLocked writes the store; a.mu is held.
func (a *askStore) saveLocked() {
	b, err := json.MarshalIndent(askFile{Next: a.next, Asks: a.asks}, "", "  ")
	if err == nil {
		err = writeFileAtomic(a.path, b)
	}
	if err != nil {
		log.Printf("dund: plan asks: %v", err)
	}
}

// put keeps ask, replacing an open one on the same step.
func (a *askStore) put(owner string, ask proto.StepAsk) proto.StepAsk {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	ask.ID = "pa" + strconv.Itoa(a.next)
	a.asks = slices.DeleteFunc(a.asks, func(r askRec) bool { return r.Session == ask.Session && r.Step == ask.Step })
	a.asks = append(a.asks, askRec{Owner: owner, StepAsk: ask})
	a.saveLocked()
	return ask
}

// take removes and returns owner's ask id.
func (a *askStore) take(owner, id string) (askRec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.asks, func(r askRec) bool { return r.ID == id && r.Owner == owner })
	if i < 0 {
		return askRec{}, false
	}
	r := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	a.saveLocked()
	return r, true
}

// restore puts back an ask taken for an answer that did not reach its
// session, unless a newer one took its step meanwhile.
func (a *askStore) restore(r askRec) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.asks, func(x askRec) bool { return x.Session == r.Session && x.Step == r.Step }) {
		return
	}
	a.asks = append(a.asks, r)
	a.saveLocked()
}

// drop removes every ask gone says is gone; whether any went.
func (a *askStore) drop(gone func(askRec) bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.asks)
	a.asks = slices.DeleteFunc(a.asks, func(r askRec) bool {
		if !gone(r) {
			return false
		}
		_ = os.Remove(filepath.Join(filepath.Dir(a.path), "asks", r.ID+".transcript.jsonl")) // its conversation kept for a fork
		return true
	})
	if len(a.asks) == n {
		return false
	}
	a.saveLocked()
	return true
}

// dropSession removes a forgotten session's asks.
func (a *askStore) dropSession(id string) {
	a.drop(func(r askRec) bool { return r.Session == id })
}

// update changes ask id with f, and saves.
func (a *askStore) update(id string, f func(r *askRec)) {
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

func (a *askStore) all() []askRec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asks)
}

// queuedPlan is the plan waiting in an owner's queue (its plan-import,
// not yet sent): what the plan list shows of an owner queued from its
// spawn.
func (ses *session) queuedPlan() (taskgraph.Graph, bool) {
	ses.actMu.Lock()
	q := slices.Clone(ses.queued)
	ses.actMu.Unlock()
	for _, c := range q {
		if ctl, ok := c.Payload.(*proto.ControlCmd); ok && ctl.ID == "plan-import" {
			var p struct {
				Text string `json:"text"`
			}
			if json.Unmarshal([]byte(ctl.Action), &p) != nil {
				return taskgraph.Graph{}, false
			}
			if g, _, probs := planfile.ParsePreamble(p.Text); g != nil && len(probs) == 0 {
				return *g, true
			}
		}
	}
	return taskgraph.Graph{}, false
}

// planDirOf is a session's plan dir (harness planDir).
func planDirOf(workspace, id string) string {
	return strings.TrimSuffix(harness.SessionFile(workspace, id), ".jsonl") + ".plan"
}

// askRoots are where a session's ask files may be: its folder and its plan
// dir, as dund knows them (not as the engine says).
func askRoots(workspace, id string) []string {
	var out []string
	for _, r := range []string{workspace, planDirOf(workspace, id)} {
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

func under(roots []string, p string) bool {
	for _, r := range roots {
		if rel, err := filepath.Rel(r, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// planAsk keeps an engine's ask on a step of its session's plan.
func (s *Service) planAsk(from *session, ask *proto.StepAsk) (proto.PeerReply, error) {
	if ask == nil {
		return proto.PeerReply{}, errors.New("plan_ask: no ask")
	}
	if strings.TrimSpace(ask.Step) == "" || strings.TrimSpace(ask.Question) == "" {
		return proto.PeerReply{}, errors.New("plan_ask: a step and a question")
	}
	a := *ask
	a.Session, a.At = from.id, time.Now().UTC().Format(time.RFC3339)
	a.Roots = askRoots(from.workspace, from.id)
	if a.Doc != "" && !under(a.Roots, a.Doc) {
		return proto.PeerReply{}, fmt.Errorf("plan_ask: the document %s is outside the session's folder and plan dir", a.Doc)
	}
	for _, p := range a.Picks {
		if !under(a.Roots, p) {
			return proto.PeerReply{}, fmt.Errorf("plan_ask: the image %s is outside the session's folder and plan dir", p)
		}
	}
	a.Fork, a.Work, a.Rev, a.Original, a.OriginalPicks = "", "", 0, "", nil
	kept := s.asks.put(from.owner, a)
	if b, err := os.ReadFile(harness.SessionFile(from.workspace, from.id)); err == nil {
		if err := os.MkdirAll(filepath.Dir(s.askTranscript(kept.ID)), 0o700); err == nil {
			_ = os.WriteFile(s.askTranscript(kept.ID), b, 0o600)
		}
	}
	return proto.PeerReply{ID: kept.ID}, nil
}

// statusWord is a step's status as the clients name it.
func statusWord(st taskgraph.Status) string {
	switch st {
	case taskgraph.Doing:
		return "doing"
	case taskgraph.Done:
		return "done"
	case taskgraph.Blocked:
		return "blocked"
	case taskgraph.Dropped:
		return "dropped"
	}
	return "todo"
}

// PlanList is principal's open plans and their open asks (proto.PlanList).
// An ask whose step is no longer blocked, or whose session is gone, is
// dropped here.
func (s *Service) PlanList(principal string) proto.PlanListing {
	out := proto.PlanListing{Plans: []proto.OpenPlan{}, Asks: []proto.StepAsk{}}
	names := s.sessionNames(principal)
	type planOf struct {
		ses *session
		g   taskgraph.Graph
		ok  bool
		at  time.Time
	}
	plans := map[string]*planOf{}
	var mine []*session
	for _, ses := range s.all() {
		if !ses.isMember(principal) {
			continue
		}
		mine = append(mine, ses)
		f := harness.SessionFile(ses.workspace, ses.id)
		p := &planOf{ses: ses}
		p.g, p.ok = harness.PlanOf(f)
		if !p.ok { // an owner queued before its plan reached it
			p.g, p.ok = ses.queuedPlan()
		}
		if st, err := os.Stat(harness.PlanFile(f)); err == nil {
			p.at = st.ModTime()
		}
		plans[ses.id] = p
	}
	// The asks still open: their session known, their step blocked.
	all := map[string]bool{}
	for _, ses := range s.all() {
		all[ses.id] = true
	}
	s.asks.drop(func(r askRec) bool {
		if !all[r.Session] {
			return true
		}
		p := plans[r.Session]
		if p == nil { // another principal's: its session is known
			return false
		}
		if r.Budget { // dund's own: open while the plan is paused for it
			p.ses.actMu.Lock()
			defer p.ses.actMu.Unlock()
			return p.ses.planPaused != "budget"
		}
		n := p.g.Get(r.Step)
		return !p.ok || n == nil || n.Status != taskgraph.Blocked
	})
	byStep := map[string]map[string]string{} // session -> step -> kind
	for _, r := range s.asks.all() {
		if r.Owner != principal || plans[r.Session] == nil {
			continue
		}
		if byStep[r.Session] == nil {
			byStep[r.Session] = map[string]string{}
		}
		byStep[r.Session][r.Step] = r.Kind
		out.Asks = append(out.Asks, s.askShown(r))
	}
	for _, ses := range mine {
		p := plans[ses.id]
		if !p.ok || len(p.g.Nodes) == 0 {
			continue
		}
		ses.actMu.Lock()
		by := ses.spawnedBy
		ses.actMu.Unlock()
		op := proto.OpenPlan{Session: ses.id, Name: names[ses.id], Workspace: ses.workspace, SpawnedBy: by, Goal: p.g.Goal,
			Total: len(p.g.Nodes), Asks: len(byStep[ses.id])}
		if by != "" && by != proto.PlanOwnerOf {
			op.SpawnedByName = names[by]
			if o := plans[by]; o != nil {
				op.SpawnedByWorkspace = o.ses.workspace
			}
		}
		if !p.at.IsZero() {
			op.At = p.at.UTC().Format(time.RFC3339)
		}
		if by != "" {
			ses.actMu.Lock()
			op.Paused, op.Budget, op.SpendUnknown = ses.planPaused, ses.budget, ses.spendUnknown
			if ses.spent != nil {
				v := *ses.spent
				op.Spend = &v
			}
			ses.actMu.Unlock()
			op.Queued = op.Paused == "" && s.planQueued(ses.id)
		}
		for _, n := range p.g.Nodes {
			if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
				op.Closed++
			}
			st := proto.OpenPlanStep{ID: n.ID, Title: n.Title, Status: statusWord(n.Status), Needs: slices.Clone(n.Needs),
				Owner: n.Owner, Ask: byStep[ses.id][n.ID]}
			if n.Status == taskgraph.Blocked {
				st.BlockedBy, st.ReadyWhen, st.Reason = planfile.BlockedBy(n), planfile.ReadyWhen(n), n.Why
			}
			st.DoneWhen, st.Body, st.Files, st.Result = n.DoneWhen, n.Details, planfile.Files(n), n.Result
			if !strings.HasPrefix(st.Owner, "child ") {
				st.Owner = "" // the parent's own marks are bookkeeping
			}
			op.Steps = append(op.Steps, st)
		}
		if op.Closed == op.Total {
			continue // done: not an open plan
		}
		out.Plans = append(out.Plans, op)
	}
	sort.SliceStable(out.Plans, func(i, j int) bool {
		a, b := out.Plans[i], out.Plans[j]
		if (a.Asks > 0) != (b.Asks > 0) {
			return a.Asks > 0
		}
		return a.At > b.At
	})
	sort.SliceStable(out.Asks, func(i, j int) bool { return out.Asks[i].At > out.Asks[j].At })
	return out
}

// ── the working copy and its revisions ────────────────────────────────

// material is what the person is shown now: the document's text and the
// images, the working copy's once the ask has one (its fork), and the
// hash of it.
type material struct {
	text  string
	picks []string
	hash  string
}

func (s *Service) materialOf(r askRec) material {
	if r.Work == "" {
		return material{text: r.DocText, picks: r.Picks}
	}
	m := material{}
	h := sha256.New()
	if r.Doc != "" {
		if b, err := os.ReadFile(filepath.Join(r.Work, filepath.Base(r.Doc))); err == nil && len(b) <= askDocMax {
			m.text = string(b)
		}
		h.Write([]byte(m.text))
	}
	if r.Kind == proto.AskChoose {
		m.picks = workImages(r.Work)
		for _, p := range m.picks {
			b, _ := os.ReadFile(p)
			h.Write([]byte(filepath.Base(p) + "\x00"))
			h.Write(b)
		}
	}
	m.hash = hex.EncodeToString(h.Sum(nil))
	return m
}

// askDocMax bounds a working copy's document as the ask's (planask.go).
const askDocMax = 256 << 10

// workImages are the images in a working copy, by name: the variants.
func workImages(dir string) []string {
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

// askShown is r as the clients see it: its material now, counted as a
// revision when it changed since last seen.
func (s *Service) askShown(r askRec) proto.StepAsk {
	a := r.StepAsk
	if r.Work == "" {
		return a
	}
	m := s.materialOf(r)
	if m.hash != r.RevHash {
		s.asks.update(r.ID, func(x *askRec) { x.RevHash, x.Rev = m.hash, x.Rev+1 })
		a.Rev = r.Rev + 1
	}
	a.Roots = append(slices.Clone(a.Roots), r.Work)
	if a.Rev > 0 {
		a.Original = r.DocText
		for _, p := range r.Picks {
			a.OriginalPicks = append(a.OriginalPicks, filepath.Base(p))
		}
		a.DocText, a.Picks = m.text, m.picks
	}
	return a
}

// ── the discussion: a fork of the owner at the ask ───────────────────

// PlanFork is the discussion of principal's ask id: the session forked
// from its owner at the ask, working in the ask's working copy, made on
// first asking. dund confines nothing itself: it writes the fork's
// sidecar (proto.AskForkState), and the fork's engine holds it to its
// folder and to the person's word (harness/askfork.go).
func (s *Service) PlanFork(principal, id string) (proto.PlanForked, error) {
	s.PlanList(principal) // drops an ask whose step moved on
	var r *askRec
	for _, x := range s.asks.all() {
		if x.ID == id && x.Owner == principal {
			r = &x
			break
		}
	}
	if r == nil {
		return proto.PlanForked{}, errNoAsk
	}
	if r.Budget {
		return proto.PlanForked{}, errors.New("a budget ask has no discussion: it is dund's, about the plan's spend")
	}
	names := s.sessionNames(principal)
	if r.Fork != "" {
		if f, err := s.Get(principal, r.Fork); err == nil {
			return proto.PlanForked{Session: f.id, Name: names[f.id], Workspace: f.workspace}, nil
		}
	}
	owner, err := s.Get(principal, r.Session)
	if err != nil {
		return proto.PlanForked{}, errNoAsk
	}
	work := filepath.Join(s.dir, "asks", r.ID)
	if err := s.askWorkCopy(*r, work); err != nil {
		return proto.PlanForked{}, fmt.Errorf("the ask's working copy: %w", err)
	}
	file, fid := harness.NewSessionFile(work)
	st := proto.AskForkState{Ask: r.ID, Owner: r.Session, Step: r.Step, Work: work}
	if err := forkTranscript(s.askTranscript(r.ID), file,
		harness.AskForkBrief(st, r.Question)); err != nil {
		_ = os.Remove(file)
		return proto.PlanForked{}, fmt.Errorf("forking the conversation: %w", err)
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeFileAtomic(harness.AskForkFile(file), b); err != nil {
		return proto.PlanForked{}, err
	}
	var args []string
	for _, name := range []string{"--model", "--url", "--data"} {
		args = append(args, copyFlag(owner.args, name)...)
	}
	sid, err := s.Create(principal, work, args, fid)
	if err != nil {
		return proto.PlanForked{}, err
	}
	m := s.materialOf(askRec{StepAsk: proto.StepAsk{Work: work, Doc: r.Doc, Kind: r.Kind}})
	s.asks.update(r.ID, func(x *askRec) { x.Fork, x.Work, x.RevHash = sid, work, m.hash })
	return proto.PlanForked{Session: sid, Name: s.sessionNames(principal)[sid], Workspace: work}, nil
}

// askWorkCopy makes the ask's working copy: the document as asked, and
// the images (a name taken twice gets its number in front).
func (s *Service) askWorkCopy(r askRec, work string) error {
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

// forkTranscript writes to dst the owner's transcript as it was at the ask
// (whole lines), each call left without a result (the plan ask's own bash
// call) given one, and the fork's brief as dun's notification last.
func forkTranscript(src, dst, brief string) error {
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
	add(agent.Entry{ID: "askfork-brief", Kind: agent.KindNotification, Content: brief})
	return os.WriteFile(dst, out.Bytes(), 0o600)
}

// ── the answer ─────────────────────────────────────────────────────────

// PlanAnswer delivers the person's answer to their ask p.ID: the control
// that records it and unblocks the step, then the message that tells the
// model, through session.send (which starts an engine asleep). The answer
// is on the version shown: with a working copy, its current revision, a
// copy of which goes into the owner's plan dir (answers/) for the owner to
// use as given. The ask is gone once both went; when they could not, it is
// kept. Dry: what it would send, nothing sent.
func (s *Service) PlanAnswer(principal string, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	s.PlanList(principal) // the step must still wait on it: PlanList drops what does not
	var found *askRec
	for _, r := range s.asks.all() {
		if r.ID == p.ID && r.Owner == principal {
			found = &r
			break
		}
	}
	if found == nil {
		return proto.PlanAnswered{}, errNoAsk
	}
	if found.Budget {
		return s.budgetAnswer(principal, *found, p)
	}
	shown := s.askShown(*found)
	what, err := answerWords(shown, p)
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	if p.Dry {
		return proto.PlanAnswered{Sent: "step " + found.Step + ": " + what}, nil
	}
	ses, err := s.Get(principal, found.Session)
	if err != nil {
		return proto.PlanAnswered{}, errNoAsk
	}
	r, ok := s.asks.take(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, errNoAsk // another answer took it
	}
	given, extra := s.answerCopy(shown, ses, p)
	if given != "" {
		what += " (" + given + ")"
	}
	ctl, _ := json.Marshal(proto.PlanAnswerCtl{Step: r.Step, Line: fmt.Sprintf("(asked %q): %s.", r.Question, what)})
	next := "carry on with it."
	switch {
	case r.Kind == proto.AskApprove && p.Approve != nil && !*p.Approve:
		next = "make the changes, then ask again (dunctl plan ask " + r.Step + " …) for the new version."
	case r.Kind == proto.AskApprove || r.Kind == proto.AskChoose:
		next = "use the version given, as given, and carry on with it."
	}
	msg := fmt.Sprintf("[plan ask] step %s (%q): %s. Step %s is unblocked ([ ] todo): %s%s", r.Step, r.Question, what, r.Step, next, extra)
	for _, c := range []any{
		&proto.ControlCmd{ID: "plan-answer", Action: string(ctl)},
		&proto.User{Content: msg},
	} {
		if err := ses.send(proto.NewCommand("", c)); err != nil {
			s.asks.restore(r)
			return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", nameOr(s.sessionNames(principal)[r.Session], r.Session), err)
		}
	}
	sent := "step " + r.Step + ": " + what
	_ = os.Remove(s.askTranscript(r.ID)) // no fork is made of an answered ask
	if r.Fork != "" {                    // the discussion stays open, and is told the ask is closed
		if f, err := s.Get(principal, r.Fork); err == nil {
			_ = f.sendIfRunning(proto.NewCommand("", &proto.ServiceNotice{Quiet: true,
				Text: "[ask discussion] The ask is closed: " + sent + ". This conversation stays open; nothing here answers it now, and dunctl plan answer says so."}))
		}
	}
	return proto.PlanAnswered{Sent: sent}, nil
}

// answerCopy puts the version answered into the owner's plan dir
// (answers/<ask>-r<rev>-<name>), and says where; for an approved document
// its text goes in the message too (at most 16 KiB), so the owner uses it
// as given.
func (s *Service) answerCopy(a proto.StepAsk, owner *session, p proto.PlanAnswer) (where, extra string) {
	var src string
	switch {
	case a.Kind == proto.AskApprove && a.Doc != "":
		src = filepath.Join(a.Work, filepath.Base(a.Doc))
	case a.Kind == proto.AskChoose && p.Pick != nil && *p.Pick < len(a.Picks):
		src = a.Picks[*p.Pick]
	default:
		return "", ""
	}
	dir := filepath.Join(planDirOf(owner.workspace, owner.id), "answers")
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

// answerWords is what the person said, as the owner is told it ("you
// chose \"B\""), or why the answer does not fit the ask. a is the ask as
// shown: a revised one is named by its revision.
func answerWords(a proto.StepAsk, p proto.PlanAnswer) (string, error) {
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
		switch {
		case p.Approve == nil:
			return "", errors.New("approve, or ask for changes with a note")
		case *p.Approve:
			if note != "" {
				return "you approved " + doc + ", with a note: " + note, nil
			}
			return "you approved " + doc, nil
		case note == "":
			return "", errors.New("say what to change: a note goes with Ask for changes")
		}
		return "you asked for changes to " + doc + ": " + note, nil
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
	}
	if note == "" {
		return "", errors.New("write your answer")
	}
	return "you answered: " + note, nil
}

// planAnswerPeer is a discussion fork's answer (dunctl plan answer, which
// the person confirmed in the fork): it answers the fork's own ask only.
func (s *Service) planAnswerPeer(from *session, p *proto.PlanAnswer) (proto.PeerReply, error) {
	if p == nil {
		return proto.PeerReply{}, errors.New("plan_answer: no answer")
	}
	for _, r := range s.asks.all() {
		if r.Fork == from.id && r.Owner == from.owner {
			a := *p
			a.ID = r.ID
			got, err := s.PlanAnswer(from.owner, a)
			return proto.PeerReply{Sent: got.Sent}, err
		}
	}
	return proto.PeerReply{}, errors.New("the ask is closed: it was answered, or its step moved on. Nothing to send")
}
