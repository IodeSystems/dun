package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Asks on plan steps (docs/sessions.md "Asks on plan steps"; aw4
// i_1ma0ssd3ea1nmnc05gctdc). `dunctl plan ask <step> "<question>"` is a
// question for the person that does NOT hold the turn, unlike `dunctl ask`:
// the step goes [!] blocked by you, dund keeps the ask (peer op plan_ask,
// keyed by session and step, durable, so the person can answer it while
// the engine sleeps), and the call returns at once. The session goes on
// with its other ready steps. The person answers in a client (the desk's
// Asks); dund then sends the control plan-answer (PlanAnswered: the answer
// recorded in the step's body, the step unblocked) and a message that
// wakes the session.
//
// An ask lives while its step is blocked: closed, dropped, unblocked by the
// model, or the session forgotten, it is gone (dund drops it as it lists).
//
// A sub-agent's is refused: its step is the parent's plan, worked by the
// parent's word, and a child's question goes to its parent (dunctl ask).

// PlanAskLink is a PeerLink that hands an ask to dund (cmd/dun's
// peerLink). A link without it (no dund) has no plan asks.
type PlanAskLink interface {
	AskPerson(ctx context.Context, ask proto.StepAsk) (id string, err error)
}

// PlanAskOpts is one `dunctl plan ask`.
type PlanAskOpts struct {
	Step, Question, Recommend, Doc, Kind, Why string
	Options, Details, Picks                   []string
}

// The ask's bounds: a document shown whole, and a choice the person can
// take in at a glance.
const (
	planAskDocMax   = 256 << 10
	planAskImageMax = 20 << 20 // the gateway's own bound (acpgw maxImage)
	planAskPicksMax = 8
)

// planAskReadyWhen is a blocked-by-you step's ready when while its ask is
// open: the model reading the plan sees what it waits for.
const planAskReadyWhen = "you answer the ask (the desk's Asks)"

// errPlanAskChild refuses a sub-agent's plan ask (Carl's brief,
// 2026-12-16: allow or refuse, and say which): refused. The plan is the
// parent's, a child changes only its own step's details, and the person's
// answer would wake the parent, not the child. The child asks its parent.
var errPlanAskChild = errors.New("a sub-agent does not ask the person on a plan step: the plan is your parent's, and the answer would go to your parent. " +
	"Ask your parent: dunctl ask \"<question>\" (then end your turn); it answers, or asks the person with dunctl plan ask")

var planAskWording = strings.NewReplacer("ask_user", "dunctl plan ask", "`recommended`", "--recommend", "`details`", "--detail")

// PlanAsk asks the person, on step o.Step, without holding the turn.
func (h *Harness) PlanAsk(ctx context.Context, o PlanAskOpts) (string, error) {
	if h.isChild() {
		return "", errPlanAskChild
	}
	link, _ := h.cfg.Peers.(PlanAskLink)
	if link == nil {
		return "", errors.New("plan ask needs dund: this session runs without it, so nothing would keep the ask. " +
			"Ask with dunctl ask (it waits for the answer), or block the step: dunctl plan block N --reason \"<question>\" --blocked-by you")
	}
	id := strings.TrimSpace(o.Step)
	q := strings.Join(strings.Fields(o.Question), " ")
	if q == "" {
		return "", errors.New(`a question: dunctl plan ask N "<question>"`)
	}
	ask, err := h.planAskMaterial(o, q)
	if err != nil {
		return "", err
	}
	cur := h.currentPlan()
	n := cur.Get(id)
	switch {
	case n == nil:
		return "", fmt.Errorf("no step %s (dunctl plan show lists them)", id)
	case n.Status == taskgraph.Done || n.Status == taskgraph.Dropped:
		return "", fmt.Errorf("step %s is closed (%s): nothing waits on an answer; reopen it or add a step", id, n.Status)
	case childOwned(n) || h.stepHasChild(id):
		return "", fmt.Errorf("step %s is a sub-agent's: it asks you with dunctl ask, and you decide or ask the person", id)
	}
	ask.Step, ask.StepTitle, ask.Goal = id, n.Title, cur.Goal
	prev := *n
	if err := h.planAskBlock(id, q); err != nil {
		return "", err
	}
	if _, err := link.AskPerson(ctx, ask); err != nil {
		h.planAskUnblock(prev) // nothing keeps the ask: the step is as it was
		return "", fmt.Errorf("plan ask: dund did not keep the ask, the step is as it was: %w", err)
	}
	what := map[string]string{proto.AskAnswer: fmt.Sprintf("%d options", len(ask.Options)), proto.AskApprove: "a document to approve",
		proto.AskChoose: fmt.Sprintf("%d images to choose from", len(ask.Picks)), proto.AskText: "their words"}[ask.Kind]
	return fmt.Sprintf("Asked the person on step %s (%s: %s). Step %s is [!] blocked by you until they answer; the ask waits in their Asks inbox, so do not wait for it. "+
		"Go on with the other ready steps. The answer arrives as a message (\"[plan ask] step %s: …\"), is recorded in the step's body, and the step is unblocked then.",
		id, ask.Kind, what, id, id) + h.readyLine(), nil
}

// planAskMaterial checks o and reads what the person is shown: the kind
// (given, else inferred), the options, the document, the images.
func (h *Harness) planAskMaterial(o PlanAskOpts, q string) (proto.StepAsk, error) {
	ask := proto.StepAsk{Question: q, Roots: h.planAskRoots(), Why: strings.TrimSpace(o.Why)}
	kind := strings.ToLower(strings.TrimSpace(o.Kind))
	picks := planfile.List(strings.Join(o.Picks, ","))
	switch {
	case kind != "":
	case len(picks) > 0:
		kind = proto.AskChoose
	case strings.TrimSpace(o.Doc) != "":
		kind = proto.AskApprove
	case len(o.Options) > 0:
		kind = proto.AskAnswer
	default:
		kind = proto.AskText
	}
	ask.Kind = kind
	extra := func(what string, given bool) error {
		if given {
			return fmt.Errorf("--%s is not for a %s ask", what, kind)
		}
		return nil
	}
	var errs []error
	switch kind {
	case proto.AskAnswer:
		var rec []string
		if r := strings.TrimSpace(o.Recommend); r != "" {
			rec = []string{r}
		}
		if msg := checkAsk(q, o.Options, o.Details, false, rec); msg != "" {
			return ask, errors.New(planAskWording.Replace(msg))
		}
		for i, op := range o.Options {
			d := ""
			if i < len(o.Details) {
				d = strings.Join(strings.Fields(o.Details[i]), " ")
			}
			ask.Options = append(ask.Options, proto.StepAskOption{Label: op, Detail: d})
		}
		ask.Recommend = strings.TrimSpace(o.Recommend)
		errs = append(errs, extra("doc", o.Doc != ""), extra("pick", len(picks) > 0))
	case proto.AskApprove:
		if strings.TrimSpace(o.Doc) == "" {
			return ask, errors.New("an approve ask shows a document: --doc <file> (markdown is rendered, anything else is shown as plain text)")
		}
		p, err := h.planAskPath(o.Doc, ask.Roots)
		if err != nil {
			return ask, fmt.Errorf("--doc: %w", err)
		}
		b, err := readCapped(p, planAskDocMax)
		switch {
		case err != nil:
			return ask, fmt.Errorf("--doc: %w", err)
		case !utf8.Valid(b) || slices.Contains(b, 0):
			return ask, fmt.Errorf("--doc %s is not text: an approve ask shows a document to read (an image to pick is --pick)", o.Doc)
		}
		ask.Doc, ask.DocText, ask.DocFormat = p, string(b), "text"
		switch strings.ToLower(filepath.Ext(p)) {
		case ".md", ".markdown", ".mdx":
			ask.DocFormat = "markdown"
		}
		errs = append(errs, extra("option", len(o.Options) > 0), extra("pick", len(picks) > 0))
	case proto.AskChoose:
		if len(picks) < 2 || len(picks) > planAskPicksMax {
			return ask, fmt.Errorf("a choose ask shows %d to %d images side by side: --pick a.png,b.png (it has %d)", 2, planAskPicksMax, len(picks))
		}
		for _, pk := range picks {
			p, err := h.planAskPath(pk, ask.Roots)
			if err == nil {
				err = isImage(p)
			}
			if err != nil {
				return ask, fmt.Errorf("--pick: %w", err)
			}
			ask.Picks = append(ask.Picks, p)
		}
		errs = append(errs, extra("option", len(o.Options) > 0), extra("doc", o.Doc != ""))
	case proto.AskText:
		errs = append(errs, extra("option", len(o.Options) > 0), extra("doc", o.Doc != ""), extra("pick", len(picks) > 0))
	default:
		return ask, fmt.Errorf("--kind %s: answer, approve, choose or text", kind)
	}
	if err := errors.Join(errs...); err != nil {
		return ask, err
	}
	return ask, nil
}

// planAskRoots are where an ask's files may be: the session's folder and
// its plan dir. The gateway serves the images from these only.
func (h *Harness) planAskRoots() []string {
	var out []string
	for _, r := range []string{h.cfg.Workspace, h.planDir()} {
		if r == "" {
			continue
		}
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

// planAskPath is p (relative to the workspace) resolved, when it is a file
// under one of roots.
func (h *Harness) planAskPath(p string, roots []string) (string, error) {
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(h.cfg.Workspace, p)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("%s: no such file", p)
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s: not a file", p)
	}
	for _, r := range roots {
		if rel, err := filepath.Rel(r, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", fmt.Errorf("%s is outside this session's folder and plan dir (%s): copy it there first", p, strings.Join(roots, ", "))
}

func readCapped(p string, max int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d KiB: shorten it, or ask about a summary", p, max>>10)
	}
	return b, nil
}

// isImage: p is an image the desk can show (its bytes say so, or an SVG
// by its name), at most planAskImageMax.
func isImage(p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if st.Size() > planAskImageMax {
		return fmt.Errorf("%s is larger than %d MiB", p, planAskImageMax>>20)
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if ct := http.DetectContentType(head); strings.HasPrefix(ct, "image/") ||
		strings.EqualFold(filepath.Ext(p), ".svg") && strings.Contains(strings.ToLower(string(head)), "<svg") {
		return nil
	}
	return fmt.Errorf("%s is not an image (PNG, JPEG, GIF, WebP or SVG)", p)
}

// planAskBlock blocks step id on the person with q, its ready when the
// answer. A step blocked already keeps its status and takes q.
func (h *Harness) planAskBlock(id, q string) error {
	return h.planEdit(func(pl *taskgraph.Graph) error {
		n := pl.Get(id)
		if n == nil {
			return fmt.Errorf("no step %s", id)
		}
		if n.Status == taskgraph.Blocked {
			n.Why = q
		} else if err := planfile.SetStatus(pl, id, taskgraph.Blocked, q); err != nil {
			return err
		}
		n = pl.Get(id)
		planfile.SetMeta(n, planfile.MetaBlockedBy, proto.PlanOwnerOf)
		planfile.SetMeta(n, planfile.MetaReadyWhen, planAskReadyWhen)
		return nil
	})
}

// planAskUnblock puts step prev.ID back as prev was (dund refused the ask).
func (h *Harness) planAskUnblock(prev taskgraph.Node) {
	_ = h.planEdit(func(pl *taskgraph.Graph) error {
		n := pl.Get(prev.ID)
		if n == nil {
			return nil
		}
		if prev.Status != taskgraph.Blocked {
			if err := planfile.SetStatus(pl, prev.ID, prev.Status, ""); err != nil {
				return err
			}
			n = pl.Get(prev.ID)
		}
		n.Why = prev.Why
		planfile.SetMeta(n, planfile.MetaBlockedBy, planfile.BlockedBy(&prev))
		planfile.SetMeta(n, planfile.MetaReadyWhen, planfile.ReadyWhen(&prev))
		return nil
	})
}

// PlanAnswered is dund's control plan-answer: the person answered the
// ask on c.Step. The answer goes into the step's body as dun's paragraph
// (planfile.AnswerPrefix, append-only as a join's notes are), and a step
// still blocked is unblocked ([ ] todo). The message that tells the model
// follows the control.
func (h *Harness) PlanAnswered(c proto.PlanAnswerCtl) (string, error) {
	id, line := strings.TrimSpace(c.Step), strings.TrimSpace(c.Line)
	if id == "" || line == "" {
		return "", errors.New("plan-answer: a step and the answer")
	}
	para := planfile.AnswerPrefix + collapseBlank(line)
	unblocked := false
	err := h.root().planEdit(func(pl *taskgraph.Graph) error {
		n := pl.Get(id)
		if n == nil {
			return fmt.Errorf("no step %s", id)
		}
		if !strings.Contains(n.Details, para) {
			n.Details = strings.TrimSpace(strings.TrimSpace(n.Details) + "\n\n" + para)
		}
		if n.Status != taskgraph.Blocked {
			return nil
		}
		if err := planfile.SetStatus(pl, id, taskgraph.Todo, ""); err != nil {
			return err
		}
		n = pl.Get(id)
		planfile.SetMeta(n, planfile.MetaBlockedBy, "")
		planfile.SetMeta(n, planfile.MetaReadyWhen, "")
		unblocked = true
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("plan-answer: %w", err)
	}
	h.root().settlePlan()
	if unblocked {
		return "plan-answer: step " + id + " answered and unblocked", nil
	}
	return "plan-answer: step " + id + " answered", nil
}

// PlanAnswerCmd is the control plan-answer's action (proto.PlanAnswerCtl as JSON).
func (h *Harness) PlanAnswerCmd(action string) string {
	var c proto.PlanAnswerCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-answer: the action is not JSON: " + err.Error()
	}
	out, err := h.PlanAnswered(c)
	if err != nil {
		return err.Error()
	}
	return out
}

// collapseBlank is s with its blank lines taken out: one paragraph.
func collapseBlank(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " \t\r"))
		}
	}
	return strings.Join(out, "\n")
}

// PlanOf is a session's plan read from its sidecar, the archived steps and
// the fold's ask node left out (dund: the Plans list); ok false with none.
func PlanOf(sessionFile string) (taskgraph.Graph, bool) {
	b, err := os.ReadFile(PlanFile(sessionFile))
	if err != nil {
		return taskgraph.Graph{}, false
	}
	var d planFileData
	if json.Unmarshal(b, &d) != nil {
		return taskgraph.Graph{}, false
	}
	g := d.Graph
	hideArchived(&g, d.Archived)
	g.Nodes = slices.DeleteFunc(g.Nodes, func(n *taskgraph.Node) bool { return n == nil || proto.IsAskNode(n.Details) })
	return g, true
}
