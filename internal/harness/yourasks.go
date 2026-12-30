package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// `dunctl asks …` (docs/asks.md "Your questions and requests: the other
// direction"): the main agent records what the person asks of it that
// needs tracking (a request for work, a question whose answer is
// significant or takes research; never a greeting or a small statement,
// and a refinement folds into its item) as it reads each message, and
// moves each item as the work goes; dund keeps
// them (peer op your_asks, internal/yourasks). Each item quotes the
// person's words exactly: the call checks the quote against their recent
// messages and sends the message it is in, so the item shows where it came
// from. A sub-agent does not record (the person's messages do not reach
// it). Accepting and dropping are the person's: no state the agent sets
// reaches them.

// YourAsksLink is a PeerLink that records the person's asks with dund
// (cmd/dun's peerLink).
type YourAsksLink interface {
	RecordAsks(ctx context.Context, r proto.YoursRecord) ([]proto.YourAsk, error)
}

// yourAsksRecent is how many of the person's latest messages a quote is
// looked for in.
const yourAsksRecent = 6

// personMessages are the person's latest messages, newest first: the
// user entries they typed (not dun's or dund's in their place).
func (h *Harness) personMessages(n int) []proto.YourQuote {
	if h.store == nil {
		return nil
	}
	es := h.store.raw()
	var out []proto.YourQuote
	for i := len(es) - 1; i >= 0 && len(out) < n; i-- {
		e := es[i]
		if e.Kind != agent.KindUser || !PersonText(e.Content) {
			continue
		}
		out = append(out, proto.YourQuote{ID: e.ID, At: time.Unix(0, e.CreatedAt).UTC(), Text: e.Content})
	}
	return out
}

// quoteNorm is s as a quote is matched: lower case, spaces collapsed,
// quotes and spaces trimmed from its ends.
func quoteNorm(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	return strings.Trim(s, " \"'“”‘’`")
}

// quotedIn is the newest of msgs that holds words, or why none does.
func quotedIn(words string, msgs []proto.YourQuote) (proto.YourQuote, error) {
	w := quoteNorm(words)
	if w == "" {
		return proto.YourQuote{}, errors.New("an --ask is the person's words")
	}
	if len(msgs) == 0 {
		return proto.YourQuote{}, errors.New("no message of the person's to record yet")
	}
	for _, m := range msgs {
		if strings.Contains(quoteNorm(m.Text), w) {
			return m, nil
		}
	}
	return proto.YourQuote{}, fmt.Errorf("%q is not in the person's latest messages: quote their words as they wrote them (the part of the message that asks it)", words)
}

// asksParams are the asks verbs' params (ctl.Verbs group "asks").
type asksParams struct {
	Asks       []string `json:"asks"`
	Kinds      []string `json:"kinds"`
	Refines    []string `json:"refines"`
	Froms      []string `json:"froms"`
	DoneWhens  []string `json:"done_whens"`
	Progress   string   `json:"progress"`
	Evidence   []string `json:"evidence"`
	DoneWhen   string   `json:"done_when"`
	ID         string   `json:"id"`
	State      string   `json:"state"`
	Resolution string   `json:"resolution"`
	Sources    []string `json:"sources"`
	Steps      []string `json:"steps"`
	Agents     []string `json:"agents"`
	Words      string   `json:"words"`
	Why        string   `json:"why"`
	All        bool     `json:"all"`
	Report     string   `json:"report"`
}

func at(l []string, i int) string {
	if i < len(l) {
		return strings.TrimSpace(l[i])
	}
	return ""
}

// errChildAsks: a sub-agent's asks call.
var errChildAsks = errors.New("a sub-agent does not record the person's asks: their messages reach your parent, which records them")

// asksAdds is p's adds, each with the message its words are in; a
// request whose call names no done when gets def, the project's.
func asksAdds(p asksParams, msgs []proto.YourQuote, def string) ([]proto.YourAskAdd, error) {
	var adds []proto.YourAskAdd
	for i, words := range p.Asks {
		m, err := quotedIn(words, msgs)
		if err != nil {
			return nil, fmt.Errorf("--ask %d: %w", i+1, err)
		}
		a := proto.YourAskAdd{Kind: at(p.Kinds, i), Words: strings.TrimSpace(words), Message: m, Refines: at(p.Refines, i), From: at(p.Froms, i),
			DoneWhen: at(p.DoneWhens, i)}
		if a.Refines == "" && a.Kind == "" {
			return nil, fmt.Errorf("--ask %d: its --kind right after it: question (your answer closes it) or request (the work does)", i+1)
		}
		if a.Refines == "" && strings.EqualFold(a.Kind, proto.YoursRequest) && a.DoneWhen == "" {
			if def == "" {
				return nil, fmt.Errorf("--ask %d: a request's --done-when right after it: what makes it done, checkable (\"merged to dev and deployed on prod\"); this project sets no default (asks.done_when in dun.json)", i+1)
			}
			a.DoneWhen = def
		}
		adds = append(adds, a)
	}
	return adds, nil
}

// askLine is one item as the agent reads it.
func askLine(it proto.YourAsk) string {
	b := it.ID + " " + it.Kind + " · " + it.State + " " + strconv.Quote(it.Words)
	if it.From != "" {
		b += " (from " + it.From + ")"
	}
	if it.Kind != proto.YoursQuestion && it.DoneWhen != "" {
		b += " · done when: " + it.DoneWhen
	}
	if len(it.Items) > 0 {
		b += " · items: " + strings.Join(it.Items, ", ")
	}
	if it.Report != "" {
		b += " · report: " + it.Report
	}
	if it.Progress != "" {
		b += " · so far: " + it.Progress
	}
	if it.Resolution != "" {
		b += " → " + it.Resolution
	}
	return b
}

// doneEvidence checks a request's done when before set says it is done:
// every plan step on it of this session's plan must be done (their done
// whens met), and a `command` in its own done when is run here (as a plan
// step's check is) and must pass, its run the evidence; with no command,
// the steps done are its evidence, else set needs evidence of its own,
// which dund requires.
func (h *Harness) doneEvidence(ctx context.Context, link YourAsksLink, set *proto.YourAskSet) error {
	open, err := link.RecordAsks(ctx, proto.YoursRecord{List: true})
	if err != nil {
		return err
	}
	var it *proto.YourAsk
	for i := range open {
		if open[i].ID == set.ID {
			it = &open[i]
		}
	}
	if it == nil {
		return nil // dund says why
	}
	dw := it.DoneWhen
	if set.DoneWhen != "" {
		dw = set.DoneWhen
	}
	// Its steps first: a request is met when its steps are (each its own
	// done when) and its own check passes.
	g := h.currentPlan()
	var done []string
	for _, id := range append(slices.Clone(it.Steps), set.Steps...) {
		n := g.Get(id)
		if n == nil {
			continue // another plan's, or gone: not this session's to judge
		}
		if n.Status != taskgraph.Done {
			return fmt.Errorf("item %s is not done: its step %s (%s) is %s. Keep it working (--state working --progress \"<what is met so far>\")", it.ID, id, n.Title, n.Status)
		}
		done = append(done, "step "+id+" done ("+n.DoneWhen+")")
	}
	if cmd := planfile.CheckCommand(dw); cmd != "" {
		c := plansvc.RunCheck(ctx, h.checkRunner(), &taskgraph.Node{DoneWhen: dw}, ctl.DefaultCheckTimeout)
		if c.Problem != "" {
			out := c.Problem
			if c.Output != "" {
				out += ":\n" + c.Output
			}
			return fmt.Errorf("item %s is not done: its done when (%s) is not met: %s\nKeep it working (--state working --progress \"<what is met so far>\")", it.ID, dw, out)
		}
		set.Evidence = append(set.Evidence, "`"+cmd+"` passed")
	}
	if len(set.Evidence) == 0 && len(it.Evidence) == 0 {
		set.Evidence = append(set.Evidence, done...) // its steps' done whens met are its evidence
	}
	return nil
}

// yourAsksLink is the root's link to dund, or why there is none.
func (h *Harness) yourAsksLink() (YourAsksLink, error) {
	link, _ := h.cfg.Peers.(YourAsksLink)
	if link == nil {
		return nil, errors.New("this session runs without dund, so nothing keeps the person's asks")
	}
	return link, nil
}

// yourAsksHandlers are asks.add, asks.set and asks.ls.
func (h *Harness) yourAsksHandlers(srv *ctl.Server) {
	do := func(f func(ctx context.Context, h *Harness, link YourAsksLink, p asksParams) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			if key := ch.discussKey(); key != "" {
				if yoursOf(key) != "" {
					return nil, errYoursDiscussion(yoursOf(key))
				}
				return nil, errChildAsks
			}
			var p asksParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			link, err := ch.yourAsksLink()
			if err != nil {
				return nil, err
			}
			out, err := f(ctx, ch, link, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("asks.add", do(func(ctx context.Context, h *Harness, link YourAsksLink, p asksParams) (string, error) {
		if len(p.Asks) == 0 {
			return "", errors.New(`each item: --ask "<their words>" --kind question|request`)
		}
		adds, err := asksAdds(p, h.personMessages(yourAsksRecent), mcpserver.AsksDoneWhen(h.cfg.Workspace))
		if err != nil {
			return "", err
		}
		got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: adds})
		if err != nil {
			return "", err
		}
		lines := []string{"Recorded:"}
		for _, it := range got {
			lines = append(lines, "  "+askLine(it))
		}
		return strings.Join(lines, "\n") + "\nMove each as the work goes: dunctl asks set <id> --state working|answered|done --resolution \"…\".", nil
	}))
	srv.Handle("asks.set", do(func(ctx context.Context, h *Harness, link YourAsksLink, p asksParams) (string, error) {
		if strings.TrimSpace(p.ID) == "" {
			return "", errors.New("the item: dunctl asks set <id> …")
		}
		set := proto.YourAskSet{ID: strings.TrimSpace(p.ID), State: strings.TrimSpace(p.State), Resolution: strings.TrimSpace(p.Resolution),
			Sources: p.Sources, Steps: p.Steps, Agents: p.Agents, Progress: strings.TrimSpace(p.Progress), Evidence: p.Evidence, DoneWhen: strings.TrimSpace(p.DoneWhen)}
		if strings.TrimSpace(p.Report) != "" {
			rep, err := h.reportFile(p.Report)
			if err != nil {
				return "", err
			}
			set.Report = rep
		}
		if strings.EqualFold(set.State, proto.YoursDone) {
			if err := h.doneEvidence(ctx, link, &set); err != nil {
				return "", err
			}
		}
		got, err := link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{set}})
		if err != nil {
			return "", err
		}
		if len(got) == 0 {
			return "", errors.New("dund changed nothing")
		}
		return askLine(got[0]), nil
	}))
	srv.Handle("asks.suggest", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p asksParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
		}
		out, err := ch.yoursSuggest(ctx, p)
		if err != nil {
			return nil, err
		}
		return text(out), nil
	})
	srv.Handle("asks.ls", do(func(ctx context.Context, h *Harness, link YourAsksLink, p asksParams) (string, error) {
		got, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: p.All})
		if err != nil {
			return "", err
		}
		if len(got) == 0 {
			if p.All {
				return "No open items of the person's.", nil
			}
			return "No open items of the person's in this session.", nil
		}
		lines := make([]string, 0, len(got))
		for _, it := range got {
			if p.All {
				lines = append(lines, askLine(it)+" · session "+acttext.RootOf(it)+" ("+it.Name+", "+it.Workspace+")")
				continue
			}
			lines = append(lines, askLine(it))
		}
		return strings.Join(lines, "\n"), nil
	}))
}

// yourAsksLine is the prompt's rule for the person's asks: for a main
// agent a person talks to, with dund to keep them (fixed for the session,
// so the prefix stays cache-stable).
func (h *Harness) yourAsksLine() string {
	if h.cfg.NonInteractive || h.cfg.Worker {
		return ""
	}
	if _, ok := h.cfg.Peers.(YourAsksLink); !ok {
		return ""
	}
	return plansvc.YourAsksLine
}
