package dund

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// dun↔dun messaging: the dund half of dunctl sessions and dunctl msg
// (proto/peer.go). A session reaches only its owner's agents. The list is
// the loaded sessions; a message reaches any registered one, its engine
// started for it (deliver).

// peerRateMax messages per peerRateWindow, per (sender, target): two sessions
// that wake each other with every reply would otherwise loop for as long as
// the provider pays.
const (
	peerRateMax    = 6
	peerRateWindow = time.Minute
)

// Wakes (USER 2026-11-18). A message still goes; what is bounded is the turn
// it starts: at most peerWakeMax wakes an hour per (sender, target), as a
// server's (harness serverwake.go). And a reply to a message that woke its
// sender's peer does not wake the sender when no person wrote in either
// session in between (A wakes B, B's reply to A rides A's next turn): two
// agents answering each other would otherwise run for as long as the
// provider pays. Over either, the message is delivered with wake false and
// the sender is told why (PeerDelivery.Unwoken).
const (
	peerWakeMax    = 20
	peerWakeWindow = time.Hour
)

// peerHop is a waking message's sessions' person counts as it went
// (session.personSeq).
type peerHop struct {
	fromSeq, toSeq uint64
}

// peerTaskMax clips a listed task line.
const peerTaskMax = 120

// sessionTask is what the session is doing: the first line of its plan's
// brief (a variable: the tests' fake engine writes none, and the real one is
// under the user's dun home).
var sessionTask = func(workspace, id string) string {
	first, _, _ := strings.Cut(harness.PlanBrief(harness.SessionFile(workspace, id)), "\n")
	return first
}

// handlePeer answers an engine's peer request. Its own goroutine, never the
// event reader's: delivering writes to another engine's stdin, and two
// readers each waiting on the other's engine would deadlock.
// eng is the engine that asked: its gateway clients are its (mcpgw.go).
func (s *Service) handlePeer(from *session, eng Engine, req proto.PeerRequest) {
	rep := s.peerDone.once(from.id, req, func() proto.PeerReply { return s.peerOp(from, eng, req) })
	// An error is the requester gone; its tool call ends on its own timeout.
	_ = from.sendLoaded(proto.NewCommand("", &rep))
}

// peerOp does a peer request (handlePeer: once, for one that changes things).
func (s *Service) peerOp(from *session, eng Engine, req proto.PeerRequest) proto.PeerReply {
	rep := proto.PeerReply{RID: req.RID}
	switch req.Op {
	case "list":
		rep.Sessions = append(s.Peers(from.owner, from.id), s.listenerRows(from.owner)...)
	case "msg":
		sender := from.id
		if req.Agent > 0 { // one of its sub-agents: its own session's address
			sender = proto.ChildSession(from.id, req.Agent)
		} else if out, ok, err := s.askNamed(from, req.To, req.Text); ok { // a reply naming ask:<id> answers it
			if err != nil {
				rep.Error = err.Error()
			}
			rep.Sent = out
			break
		}
		d, err := s.PeerSend(from.owner, sender, req.To, req.Text, req.Wake)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID, rep.Name, rep.Busy, rep.Started, rep.Queued, rep.Unwoken = d.ID, d.Name, d.Busy, d.Started, d.Queued, d.Unwoken
	case "sched":
		if req.Sched == nil {
			rep.Error = "sched: no operation"
			break
		}
		r, err := s.schedOp(from, *req.Sched)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Sched = &r
	case "plan_spawn":
		r, err := s.planSpawn(from, req.Spawn)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID, rep.Name, rep.Sent, rep.Started = r.ID, r.Name, r.Sent, r.Started
	case "plan_ask":
		r, err := s.planAsk(from, req.Ask)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID, rep.Asked = r.ID, r.Asked
	case "move_ask":
		if req.Move == nil {
			rep.Error = "move_ask: no move"
			break
		}
		v, err := s.modelMoveAsk(from, *req.Move)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Move, rep.ID, rep.Sent = v.Verdict, v.Ask, v.Note
	case "ask_answer":
		if req.Answer == nil {
			rep.Error = "ask_answer: no answer"
			break
		}
		out, err := s.askAnswer(from, *req.Answer)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Sent = out
	case "ask_record":
		rec := s.askRecord(from)
		rep.Asks = &rec
	case "proposal_status":
		if req.Proposal == nil {
			rep.Error = "proposal_status: no proposal"
			break
		}
		st := s.asks.Status(from.id, req.Proposal.ID, req.Proposal.Artifacts)
		rep.Proposal = &st
	case "proposal_withdraw":
		if req.Proposal == nil {
			rep.Error = "proposal_withdraw: no proposal"
			break
		}
		if r, ok := s.asks.ByID(req.Proposal.ID); ok && r.Session != from.id {
			// Another session's: its parent's to withdraw (planasks.go).
			if err := s.parentWithdraw(from, r, req.Proposal.Withdraw); err != nil {
				rep.Error = err.Error()
			} else {
				rep.ID = r.ID
			}
			break
		}
		e, err := s.asks.Withdraw(from.id, req.Proposal.ID, req.Proposal.By, req.Proposal.Withdraw)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID = e.ID
	case "proposal_interpret":
		if req.Proposal == nil || req.Proposal.Interpret == nil {
			rep.Error = "proposal_interpret: no reading"
			break
		}
		sent, err := s.interpret(from, req.Proposal.ID, *req.Proposal.Interpret)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID, rep.Name = req.Proposal.ID, sent
	case "subject_end":
		if err := s.endSubject(from, req.Subject); err != nil {
			rep.Error = err.Error()
		}
	case "subject_edit":
		got, err := s.subjectEdit(from, req.Subject)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Sent = got
	case "decide":
		d, err := s.decideFor(from, req.Decision)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID = d.ID
	case "your_asks":
		r, err := s.yoursRecord(from, req.Yours)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Yours = r
	case "plan_refs":
		g, err := s.planRefs(from, req.Refs)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.Graph = g
	case "query":
		r, err := s.query(from, req.Text)
		if err != nil {
			rep.Error = err.Error()
		} else {
			rep.Query = &r
		}
	case "tree_spend":
		// The spend of the sessions under the asking one (briefchild.go):
		// its /budget adds its own and says it against the cost.
		if v, known := s.underSpent(from.id); known {
			rep.Spent = &v
		}
	case "plan_report":
		r, err := s.planReport(from, req.Text)
		if err != nil {
			rep.Error = err.Error()
		}
		rep.ID, rep.Name = r.ID, r.Name
	case "servers":
		s.announceServers(from)
	case "oauth":
		if req.OAuth == nil {
			rep.Error = "oauth: no request"
			break
		}
		rep.OAuth = s.OAuth(context.Background(), from, *req.OAuth)
		rep.Error = rep.OAuth.Error
	case "mcp_share", "mcp_release":
		if req.Share == nil {
			rep.Error = req.Op + ": no request"
			break
		}
		var err error
		if rep.Share, err = s.mcpShare(from, eng, req.Op, req.Share); err != nil {
			rep.Error = err.Error()
		}
	default:
		rep.Error = fmt.Sprintf("unknown peer op %q", req.Op)
	}
	return rep
}

// Peers is principal's live sessions, as dun_list shows them, in id order;
// self is the asking session, marked You.
func (s *Service) Peers(principal, self string) []proto.PeerSession {
	var out []proto.PeerSession
	for _, ses := range s.all() {
		if !ses.isMember(principal) || !ses.loaded() {
			continue
		}
		row := ses.peerRow(self)
		row.Shared = ses.owner != principal
		out = append(out, row)
	}
	nameSessions(out)
	return out
}

// PeerDelivery is what PeerSend did.
type PeerDelivery struct {
	ID      string // the target's id
	Name    string // and its name
	Busy    bool   // it was in a turn: the message rides that turn
	Started bool   // it was idle and woken: a turn starts there
	Queued  bool   // idle, not woken: dund is upgrading; woken after the restart
	// Unwoken: wake was asked and not given, and why (peerWake).
	Unwoken string
}

// PeerSend delivers text from session from (a sub-agent's <id>.<n> too)
// to an agent of principal's: an address (proto.ParseAddress), an id, a
// name as resolveSession takes it, or a listener (dun msg --name). The one
// message route (docs/notes/coordinators-and-asks.md increment 5): dunctl
// msg, a plan owner's report and dun msg from a shell all deliver here.
func (s *Service) PeerSend(principal, from, to, text string, wake bool) (PeerDelivery, error) {
	to = strings.TrimSpace(to)
	switch {
	case to == "":
		return PeerDelivery{}, errors.New("a message needs an address: " + addressForms)
	case strings.TrimSpace(text) == "":
		return PeerDelivery{}, errors.New("a message needs words")
	}
	src, err := s.Get(principal, from)
	if err != nil {
		return PeerDelivery{}, err
	}
	name := nameOr(s.sessionNames(principal)[src.id], src.id)
	// A listener (dun msg --name): queued for it, from this session's name.
	if ok, _, err := s.deliverBox(principal, src.id, name, to, text); ok {
		return PeerDelivery{ID: to, Name: to}, err
	}
	return s.deliver(principal, message{from: src.id, fromName: name, src: src, to: to, text: text, wake: wake})
}

// message is one message for deliver: its sender's address and name (a
// session, or a listener's msg:<name>), the sending session (nil: a
// listener or a shell), its target as written, and whether a person sent
// it (dun msg from a shell: an upgrade does not hold its wake).
type message struct {
	from, fromName string
	src            *session
	to, text       string
	wake, human    bool
	// step is a step's child's settle report (briefchild.go), nil else.
	step *proto.StepReport
	// reverses is the person's reversal of the target's decision
	// (decisions.go), nil else.
	reverses *proto.DecisionRef
}

// deliver resolves m's target as a scheduled message's (resolveSession)
// and sends it the scheduler's way (session.send): an engine not running is
// started for it, and a plan owner waiting for a slot gets it with its
// slot. A sub-agent's goes on its parent's engine (writeHosted).
func (s *Service) deliver(principal string, m message) (PeerDelivery, error) {
	id, err := s.resolveSession(principal, m.to)
	if err != nil {
		return PeerDelivery{}, err
	}
	if id == m.from {
		return PeerDelivery{}, errors.New("that is you: a message is for another agent")
	}
	ses, err := s.Get(principal, id)
	if err != nil {
		return PeerDelivery{}, err
	}
	name := nameOr(s.sessionNames(principal)[id], id)
	if m.reverses == nil && !s.peerAllow(m.from, id, time.Now()) { // a person's reversal is theirs, not a peer's: once per decision (ClaimReversal)
		return PeerDelivery{}, fmt.Errorf("rate limit: at most %d messages a minute to %s: wait for its reply", peerRateMax, name)
	}
	if s.stopReason() != "" {
		return PeerDelivery{}, errRestarting
	}
	wake, unwoken := m.wake, ""
	if wake && m.src != nil {
		if unwoken = s.peerWake(m.src, ses, time.Now()); unwoken != "" {
			wake = false
			log.Printf("dund: message: %s -> %s not woken: %s", m.from, id, unwoken)
		}
	}
	d := PeerDelivery{ID: id, Name: name, Busy: ses.busy(), Unwoken: unwoken}
	d.Started = wake && !d.Busy
	if d.Started && !m.human && s.UpgradeStatus() != nil {
		// Its engine is held (proto.UpgradeHold): it keeps the message,
		// and is woken for it after the restart.
		d.Started, d.Queued = false, true
	}
	msg := proto.PeerMsg{From: m.from, FromName: m.fromName, Text: m.text, Wake: wake, Human: m.human, Step: m.step, Reverses: m.reverses}
	if err := ses.send(proto.NewCommand("", &msg)); err != nil {
		return PeerDelivery{}, fmt.Errorf("%s: %w", name, err)
	}
	return d, nil
}

// nameSessions names each row "<folder>:<hhmmss>" (USER 2026-10-23). folder
// is the (source) workspace's base name, never a worktree's; workspaces that share one but differ get
// parent folders until they do not (src/dun vs old/dun), and the others keep
// the plain base name. hhmmss is the id past its date ("20261021-222836" →
// "222836"). A name still shared (one workspace, one time of day, two dates)
// falls back to the id, for each session that shares it.
func nameSessions(rows []proto.PeerSession) {
	byBase := map[string][]string{} // base name → its distinct workspaces
	for _, r := range rows {
		ws := filepath.Clean(r.Workspace)
		b := filepath.Base(ws)
		if !slices.Contains(byBase[b], ws) {
			byBase[b] = append(byBase[b], ws)
		}
	}
	folder := map[string]string{} // workspace → its folder part
	for _, wss := range byBase {
		// Each workspace takes the fewest components that tell it from every
		// other in its group: src/dun beside old/dun, x/src/dun beside
		// b/src/dun.
		for _, ws := range wss {
			n := 1
			for ; n < 64; n++ {
				unique := true
				for _, o := range wss {
					if o != ws && lastParts(o, n) == lastParts(ws, n) {
						unique = false
						break
					}
				}
				if unique {
					break
				}
			}
			folder[ws] = lastParts(ws, n)
		}
	}
	count := map[string]int{}
	for i := range rows {
		rows[i].Name = folder[filepath.Clean(rows[i].Workspace)] + ":" + timeOfID(rows[i].ID)
		count[rows[i].Name]++
	}
	for i := range rows {
		if count[rows[i].Name] > 1 {
			rows[i].Name = rows[i].ID
		}
	}
}

// lastParts is the last n components of path p.
func lastParts(p string, n int) string {
	parts := strings.Split(strings.Trim(filepath.ToSlash(p), "/"), "/")
	if n > len(parts) {
		n = len(parts)
	}
	return strings.Join(parts[len(parts)-n:], "/")
}

// timeOfID is a session id past its date part: "20261021-222836" →
// "222836", "20261021-222836-2" → "222836-2". An id of another shape is
// itself.
func timeOfID(id string) string {
	if _, rest, ok := strings.Cut(id, "-"); ok && rest != "" {
		return rest
	}
	return id
}

// peerAllow counts a message from → to at now, reporting whether it is
// within the rate.
func (s *Service) peerAllow(from, to string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerSent == nil {
		s.peerSent = map[[2]string][]time.Time{}
	}
	key := [2]string{from, to}
	var kept []time.Time
	for _, t := range s.peerSent[key] {
		if now.Sub(t) < peerRateWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) >= peerRateMax {
		s.peerSent[key] = kept
		return false
	}
	s.peerSent[key] = append(kept, now)
	return true
}

// peerWake decides whether a waking message from → to may wake: "" yes
// (and it is counted), else why not.
func (s *Service) peerWake(from, to *session, now time.Time) string {
	fromSeq, toSeq := from.personCount(), to.personCount()
	// A word to the sender's own parent (its spawner, a sub-agent's
	// session) may always wake it, within the hourly cap: the parent is in
	// charge of the child, and a report must not wait for the parent's
	// next turn because the parent's message woke the child. A word to the
	// sender's own child may too (a step sent back by its done-when check,
	// the parent's answer to a report): the child's turn is the work
	// (trial s2d).
	toParent := s.parentOf(from.id) == to.id || s.parentOf(to.id) == from.id
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerWoke == nil {
		s.peerWoke = map[[2]string][]time.Time{}
		s.peerHops = map[[2]string]peerHop{}
	}
	// to woke from, and nobody wrote in either since: this is the reply.
	if h, ok := s.peerHops[[2]string{to.id, from.id}]; ok && !toParent && h.fromSeq == toSeq && h.toSeq == fromSeq {
		delete(s.peerHops, [2]string{to.id, from.id})
		return "a reply to a message that woke this session, with no message from a person in either session since; it reads it at its next turn"
	}
	key := [2]string{from.id, to.id}
	var kept []time.Time
	for _, t := range s.peerWoke[key] {
		if now.Sub(t) < peerWakeWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) >= peerWakeMax {
		s.peerWoke[key] = kept
		return fmt.Sprintf("this session woke it %d times in the last hour, the most it may; it reads it at its next turn", peerWakeMax)
	}
	s.peerWoke[key] = append(kept, now)
	s.peerHops[key] = peerHop{fromSeq: fromSeq, toSeq: toSeq}
	return ""
}

// personCount is how many messages the person typed in this session.
func (s *session) personCount() uint64 {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.personSeq
}

// loaded: an engine runs this session now.
func (s *session) loaded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running && s.eng != nil
}

// busy: in a turn, or waiting on a question inside one.
func (s *session) busy() bool {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.inTurn || s.asking
}

// peerRow is the session's row, unnamed (nameSessions names the list).
func (s *session) peerRow(self string) proto.PeerSession {
	s.actMu.Lock()
	wt, branch, last, active := s.worktree, s.branch, s.lastUser, s.lastActive
	s.actMu.Unlock()
	if mt, ok := transcriptTime(s.workspace, s.id); ok {
		active = mt
	}
	if branch == "" {
		branch = gitBranch(s.workspace)
	}
	// Workspace is what the session was created in — the source checkout,
	// also when the engine works in a dun worktree — so the name never
	// becomes a dun-worktree-XXXX directory's.
	row := proto.PeerSession{ID: s.id, Workspace: s.workspace, Worktree: wt, Branch: branch, State: "idle",
		Attached: s.log.Subscribers(), You: s.id == self, LastActive: rfc3339(active), SpawnedBy: s.spawner()}
	if s.busy() {
		row.State = "busy"
	}
	task := sessionTask(s.workspace, s.id)
	if task == "" {
		task = last
	}
	row.Task = clipLine(task, peerTaskMax)
	return row
}

func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// gitBranch is the branch checked out in dir, read from its HEAD (a worktree's
// .git is a file naming the real git dir); "" when there is none or HEAD is
// detached.
func gitBranch(dir string) string {
	gitDir := filepath.Join(dir, ".git")
	if b, err := os.ReadFile(gitDir); err == nil {
		p, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
		if !ok {
			return ""
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		gitDir = p
	}
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: refs/heads/")
	if !ok {
		return ""
	}
	return ref
}

// sendLoaded writes a command to the engine that runs now; it never starts
// one. An engine spawning now is waited for (lockSettled) and is sent it.
func (s *session) sendLoaded(c proto.Command) error {
	s.lockSettled()
	defer s.mu.Unlock()
	if s.eng == nil || !s.running {
		return errors.New("engine not running")
	}
	return s.write(c)
}

// announceServers passes on that from wrote the global server file: every
// other loaded session of its owner is told (proto.ServersChanged).
func (s *Service) announceServers(from *session) {
	for _, ses := range s.all() {
		if ses != from && ses.isMember(from.owner) && ses.loaded() {
			_ = ses.sendLoaded(proto.NewCommand("", &proto.ServersChanged{}))
		}
	}
}
