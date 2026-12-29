package dund

import (
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A brief's child (6c; docs/sessions.md "Sub-agents", "The queue";
// docs/notes/coordinators-and-asks.md): `dunctl agent run --brief` asks
// for a spawned session by the one spawn request (PlanSpawnReq.Brief).
// dund registers it as it does a plan owner (spawnOwner): an id of its
// own (newOwnerFile), SpawnedBy, its grant, a slot in the one queue. What
// differs:
//
//   - Its first command is its brief, nothing else (no plan-owner, no
//     until): the brief is its whole first message.
//   - Its start settings (childRec) are flags dund adds at each start
//     (spawnArgs), as the grant's new flags are: an older dund, which reads
//     no Child, starts it without them, on its spawner's model.
//   - Its turn's end is its report: dund sends its last reply to its
//     spawner by the one message verb (PeerSend), "<child> finished: …"
//     (settleReport). An engine's exit is no report.
//   - The queue does not hold it by the folder lock (OwnerNow.Beside): it
//     works beside its spawner, as an in-process child did. agents.max
//     caps one spawner's children running at once.

// childRec is a brief's child's start settings, kept in the registry
// (record.Child): flags at each start (flags). Nil: not a brief's child.
type childRec struct {
	// Effort is the call's effort on the scale ("" the saved /effort).
	Effort string `json:"effort,omitempty"`
	// Skills are the skills it starts wearing.
	Skills []string `json:"skills,omitempty"`
	// Rules: "workspace" loads its folder's rules files; "" leaves them
	// out (its brief names them).
	Rules string `json:"rules,omitempty"`
}

// flags are c's engine flags.
func (c *childRec) flags() []string {
	if c == nil {
		return nil
	}
	var out []string
	if c.Effort != "" {
		out = append(out, "--effort", c.Effort)
	}
	if len(c.Skills) > 0 {
		out = append(out, "--skill", strings.Join(c.Skills, ","))
	}
	if c.Rules != "workspace" {
		out = append(out, "--workspace-rules=off")
	}
	return out
}

// briefChild: ses is a brief's child. Takes actMu.
func (ses *session) briefChild() bool {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.child != nil
}

// providerArgs is the --url of a saved provider req names ("" none).
func providerArgs(provider string) ([]string, error) {
	if provider = strings.TrimSpace(provider); provider == "" {
		return nil, nil
	}
	p, ok := dunconfig.LoadConfig().Named(provider)
	if !ok {
		return nil, fmt.Errorf("plan_spawn: no saved provider %q", provider)
	}
	return []string{"--url", p.URL}, nil
}

// agentsMax is agents.max now: one session's children running at once
// (config.json's nudges and the env; harness.AgentsMax). Tests swap it.
var agentsMax = func() int { return harness.AgentsMax(dunconfig.LoadConfig().Nudges, os.Getenv) }

// noteReply keeps a brief's child's last reply, for its report. actMu
// held (track).
func (ses *session) noteReply(m *proto.Message) {
	if ses.child != nil && m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
		ses.lastReply = m.Content
	}
}

// noteSettle is a brief's child's turn end: its report goes to its
// spawner, off the event reader. An interrupted turn is no report: the
// person (or its spawner) stopped it, and says what next. actMu held.
func (ses *session) noteSettle(d *proto.Done) {
	if ses.child == nil || ses.spawnedBy == "" || ses.spawnedBy == plansvc.Person || d.Reason == "interrupted" {
		return
	}
	reply, to := ses.lastReply, ses.spawnedBy
	ses.lastReply = ""
	ses.svc.bg.Go(func() { ses.svc.settleReport(ses, to, reply) })
}

// settleReport sends a brief's child's last reply to its spawner by the
// one message verb, waking it.
func (s *Service) settleReport(ses *session, to, reply string) {
	name := nameOr(s.sessionNames(ses.owner)[ses.id], ses.id)
	if strings.TrimSpace(reply) == "" {
		reply = "(no reply)"
	}
	if _, err := s.PeerSend(ses.owner, ses.id, to, settleText(name, reply), true); err != nil {
		log.Printf("dund: %s's report to %s: %v", ses.id, to, err)
	}
}

// settleText is a child's report as its spawner reads it.
func settleText(name, reply string) string { return name + " finished: " + strings.TrimSpace(reply) }

// ── the tree ───────────────────────────────────────────────────────────

// children is every session ses's id spawned, directly.
func (s *Service) children(id string) []*session {
	var out []*session
	for _, c := range s.all() {
		if c.spawner() == id {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b *session) int { return strings.Compare(a.id, b.id) })
	return out
}

// descendants is every session under id by SpawnedBy, deepest first (a
// cascade stops a child before its parent), bounded by maxGrantChain.
func (s *Service) descendants(id string) []*session {
	var out []*session
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if depth >= maxGrantChain {
			return
		}
		for _, c := range s.children(id) {
			walk(c.id, depth+1)
			out = append(out, c)
		}
	}
	walk(id, 0)
	return out
}

// treeRoot is the root of id's tree by SpawnedBy: the first session up
// its chain that no session spawned.
func (s *Service) treeRoot(id string) string {
	for range maxGrantChain {
		up := s.parentOf(id)
		if up == "" || up == plansvc.Person || s.byID(up) == nil {
			return id
		}
		id = up
	}
	return id
}

// ── the budget over the subtree ────────────────────────────────────────

// subtreeSpent is the spend of id and every session under it, as their
// engines last reported it: summed from the sessions now, never stored.
func (s *Service) subtreeSpent(id string) float64 {
	sum := 0.0
	for _, ses := range append(s.descendants(id), s.byID(id)) {
		if ses == nil {
			continue
		}
		ses.actMu.Lock()
		if ses.spend.Spent != nil {
			sum += *ses.spend.Spent
		}
		ses.actMu.Unlock()
	}
	return sum
}

// budgetAbove is the first session at or up id's chain whose budget its
// subtree's spend has reached, or that is paused at it; nil none.
func (s *Service) budgetAbove(id string) *session {
	for range maxGrantChain {
		ses := s.byID(id)
		if ses == nil {
			return nil
		}
		ses.actMu.Lock()
		b, up := ses.spend, ses.spawnedBy
		ses.actMu.Unlock()
		if b.Paused != "" || (b.Limit > 0 && !b.Once && s.subtreeSpent(id) >= b.Limit) {
			return ses
		}
		if up == "" || up == plansvc.Person {
			return nil
		}
		id = up
	}
	return nil
}

// budgetCheckUp trips the budget of ses and of each session up its
// chain whose subtree's spend reached it: a child's spend counts against
// its spawner's budget too. Off the event reader (it takes each
// session's actMu in turn).
func (s *Service) budgetCheckUp(ses *session) {
	for up := ses.id; up != "" && up != plansvc.Person; {
		p := s.byID(up)
		if p == nil {
			return
		}
		sum := s.subtreeSpent(up)
		p.actMu.Lock()
		trip := !p.tripping && p.spend.Over(sum)
		if trip {
			p.tripping = true
		}
		next := p.spawnedBy
		p.actMu.Unlock()
		if trip {
			s.budgetTrip(p)
		}
		up = next
	}
}

// errBudgetSpent refuses a spawn under a budget its subtree has spent.
func errBudgetSpent(ses *session) error {
	return fmt.Errorf("plan_spawn: session %s's budget is spent by its tree (its own spend and its children's): no new session starts under it; the person decides (its budget ask)", ses.id)
}
