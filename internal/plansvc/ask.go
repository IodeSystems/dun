package plansvc

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Asks on plan steps, the step side (docs/sessions.md "Asks on plan
// steps"): a question for the person that does not hold the turn. The
// step goes [!] blocked by you with the question, a durable store keeps
// the ask (dund's, keyed by plan and step), and the verb returns at once.
// When the person answers, the answer goes into the step's body as dun's
// paragraph (planfile.AnswerPrefix) and a step still blocked is unblocked.
// The store and the answer's delivery are the host's.

// Ask is one ask on a plan step, as the host's store keeps it and a
// client shows it: the wire type.
type Ask = proto.StepAsk

// AskOption is one option of a choose ask (or a clarify's reading).
type AskOption = proto.StepAskOption

// The ask kinds: the four (proto.AskKind reads the old words).
const (
	AskChoose  = proto.AskChoose
	AskApprove = proto.AskApprove
	AskClarify = proto.AskClarify
	AskOutbox  = proto.AskOutbox
)

// AskOpts is one plan ask, as its caller gives it.
type AskOpts struct {
	Step, Question, Recommend, Doc, Kind, Why string
	Options, Details, Picks                   []string
	// A clarify ask's: its readings (each with what it would do), whose
	// call it is (planfile.Decides' form: "<who>: <why>"), and the request
	// it is about.
	Readings           []planfile.Reading
	Decides, InReplyTo string
}

// The ask's bounds: a document shown whole, and a choice the person can
// take in at a glance.
const (
	AskDocMax   = 256 << 10
	AskImageMax = 20 << 20 // the gateway's own bound (acpgw maxImage)
	AskPicksMax = 8
)

// AskReadyWhen is a blocked-by-you step's ready when while its ask is
// open: the model reading the plan sees what it waits for.
const AskReadyWhen = "you answer the ask (the desk's Asks)"

// askWording puts a choice's refusal (CheckChoice, in ask_user's words)
// in plan ask's.
var askWording = strings.NewReplacer("ask_user", "dunctl plan ask", "`recommended`", "--recommend", "`details`", "--detail")

// ChoiceMinOptions is the fewest options a choice offers.
const ChoiceMinOptions = 2

// CheckChoice is what is wrong with a question and its options, in
// ask_user's words ("" nothing): at least two options, one detail per
// option at most, and the one recommended (multi: any number, none too)
// named exactly.
func CheckChoice(question string, options, details []string, multi bool, recommended []string) string {
	if strings.TrimSpace(question) == "" {
		return "ask_user requires a question"
	}
	n := 0
	for _, o := range options {
		if strings.TrimSpace(o) != "" {
			n++
		}
	}
	if n < ChoiceMinOptions {
		return "ask_user needs at least two concrete options (the user can still type their own answer) " +
			"and the one you recommend in `recommended` — ask again"
	}
	if len(details) > len(options) {
		return "ask_user has more `details` than options: one per option, in their order — ask again"
	}
	switch {
	case len(recommended) > 1:
		return "ask_user `recommended` names " + strconv.Itoa(len(recommended)) + " options: recommend one, " +
			"the one you would pick — ask again"
	case !multi && len(recommended) == 0:
		return "ask_user needs the one option you recommend in `recommended` — ask again"
	}
	for _, r := range recommended {
		if !slices.Contains(options, r) {
			return "ask_user `recommended` must name options exactly as written — ask again"
		}
	}
	return ""
}

// BuildAsk checks o and reads what the person is shown: the kind (given,
// else inferred), the options, the document, the images. q is the
// question, one line; a relative path is workspace's; files must be under
// one of roots (AskRoots).
func BuildAsk(o AskOpts, q, workspace string, roots []string) (Ask, error) {
	ask := Ask{Question: q, Roots: roots, Why: strings.TrimSpace(o.Why)}
	kind := proto.AskKind(strings.ToLower(strings.TrimSpace(o.Kind))) // answer and text: the old words
	picks := planfile.List(strings.Join(o.Picks, ","))
	switch {
	case kind != "":
	case len(picks) > 0, len(o.Options) > 0:
		kind = AskChoose
	case strings.TrimSpace(o.Doc) != "":
		kind = AskApprove
	default:
		kind = AskClarify
	}
	ask.Kind = kind
	extra := func(what string, given bool) error {
		if given {
			return fmt.Errorf("--%s is not for a %s ask", what, kind)
		}
		return nil
	}
	var errs []error
	switch {
	case kind == AskChoose && len(picks) == 0:
		var rec []string
		if r := strings.TrimSpace(o.Recommend); r != "" {
			rec = []string{r}
		}
		if msg := CheckChoice(q, o.Options, o.Details, false, rec); msg != "" {
			return ask, errors.New(askWording.Replace(msg))
		}
		for i, op := range o.Options {
			d := ""
			if i < len(o.Details) {
				d = strings.Join(strings.Fields(o.Details[i]), " ")
			}
			ask.Options = append(ask.Options, AskOption{Label: op, Detail: d})
		}
		ask.Recommend = strings.TrimSpace(o.Recommend)
		errs = append(errs, extra("doc", o.Doc != ""))
	case kind == AskApprove:
		if strings.TrimSpace(o.Doc) == "" {
			return ask, errors.New("an approve ask shows a document: --doc <file> (markdown is rendered, anything else is shown as plain text)")
		}
		p, err := AskPath(o.Doc, workspace, ask.Roots)
		if err != nil {
			return ask, fmt.Errorf("--doc: %w", err)
		}
		b, err := readCapped(p, AskDocMax)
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
	case kind == AskChoose:
		if len(o.Options) > 0 {
			return ask, errors.New("a choose ask offers options (--option) or images (--pick), not both")
		}
		if len(picks) < 2 || len(picks) > AskPicksMax {
			return ask, fmt.Errorf("a choose ask shows %d to %d images side by side: --pick a.png,b.png (it has %d)", 2, AskPicksMax, len(picks))
		}
		for _, pk := range picks {
			p, err := AskPath(pk, workspace, ask.Roots)
			if err == nil {
				err = isImage(p)
			}
			if err != nil {
				return ask, fmt.Errorf("--pick: %w", err)
			}
			ask.Picks = append(ask.Picks, p)
		}
		errs = append(errs, extra("option", len(o.Options) > 0), extra("doc", o.Doc != ""))
	case kind == AskClarify && len(o.Readings) == 0 && strings.TrimSpace(o.Decides) == "":
		// A plain question: the person's words (the old kind text).
		errs = append(errs, extra("option", len(o.Options) > 0), extra("doc", o.Doc != ""), extra("pick", len(picks) > 0))
	case kind == AskClarify:
		if len(o.Readings) < 2 {
			return ask, errors.New("a clarify ask has two or more readings, each with what it would do")
		}
		rec := strings.TrimSpace(o.Recommend)
		for _, r := range o.Readings {
			ask.Options = append(ask.Options, AskOption{Label: r.Label, Detail: strings.Join(strings.Fields(r.Does), " ")})
		}
		if !slices.ContainsFunc(ask.Options, func(op AskOption) bool { return op.Label == rec }) {
			return ask, errors.New("a clarify ask recommends one of its readings, named exactly")
		}
		who, why := planfile.Decides(o.Decides)
		if who == "" || why == "" {
			return ask, errors.New("a clarify ask says whose call it is and why: decides: you|requester|<name>: <why>")
		}
		if who == planfile.DecidesFindable {
			return ask, errors.New("decides: findable: the answer is in the code, the docs, the history or the thread: look it up, do not ask")
		}
		ask.Recommend, ask.Decides, ask.DecidesWhy, ask.InReplyTo = rec, who, why, strings.TrimSpace(o.InReplyTo)
		errs = append(errs, extra("option", len(o.Options) > 0), extra("doc", o.Doc != ""), extra("pick", len(picks) > 0))
	default:
		return ask, fmt.Errorf("--kind %s: choose, approve or clarify", kind)
	}
	if err := errors.Join(errs...); err != nil {
		return ask, err
	}
	return ask, nil
}

// AskRoots are where an ask's files may be: each dir, its symlinks
// resolved ("" skipped). The gateway serves the images from these only.
func AskRoots(dirs ...string) []string {
	var out []string
	for _, r := range dirs {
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

// AskPath is p (relative to workspace) resolved, when it is a file under
// one of roots.
func AskPath(p, workspace string, roots []string) (string, error) {
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(workspace, p)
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
// by its name), at most AskImageMax.
func isImage(p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if st.Size() > AskImageMax {
		return fmt.Errorf("%s is larger than %d MiB", p, AskImageMax>>20)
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

// AskStep is the step an ask goes on, refused when there is none or it
// is closed: nothing waits on an answer.
func AskStep(g *taskgraph.Graph, id string) (*taskgraph.Node, error) {
	n := g.Get(id)
	switch {
	case n == nil:
		return nil, fmt.Errorf("no step %s (dunctl plan show lists them)", id)
	case n.Status == taskgraph.Done || n.Status == taskgraph.Dropped:
		return nil, fmt.Errorf("step %s is closed (%s): nothing waits on an answer; reopen it or add a step", id, n.Status)
	}
	return n, nil
}

// AskBlock is the edit that blocks step id on the person with q, its
// ready when the answer. A step blocked already keeps its status and
// takes q.
func AskBlock(id, q string) func(*taskgraph.Graph) error {
	return func(pl *taskgraph.Graph) error {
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
		planfile.SetMeta(n, planfile.MetaReadyWhen, AskReadyWhen)
		if planfile.Ask(n) == "" {
			planfile.SetMeta(n, planfile.MetaAsk, q) // the file shows the question as the ask
		}
		return nil
	}
}

// AskUnblock is the edit that puts step prev.ID back as prev was (the
// store refused the ask).
func AskUnblock(prev taskgraph.Node) func(*taskgraph.Graph) error {
	return func(pl *taskgraph.Graph) error {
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
		for _, k := range planfile.AskFields {
			planfile.SetMeta(n, k, planfile.Meta(&prev, k))
		}
		planfile.SetMeta(n, planfile.MetaBlockedBy, planfile.BlockedBy(&prev))
		planfile.SetMeta(n, planfile.MetaReadyWhen, planfile.ReadyWhen(&prev))
		return nil
	}
}

// AnswerStep is the edit that records the person's answer line on step id:
// dun's paragraph in its body (append-only, as a join's notes are), and a
// step still blocked unblocked to todo (*unblocked set).
func AnswerStep(id, line string, unblocked *bool) func(*taskgraph.Graph) error {
	return AnswerStepCtl(proto.PlanAnswerCtl{Step: id, Line: line}, unblocked)
}

// AnswerStepCtl is AnswerStep for the control plan-answer c: with
// c.BlockedBy (a clarify asked of someone), the step stays blocked, now by
// them, its ready when c.ReadyWhen.
//
// The ask's fields go with the answer; an outbox item's stay (its why
// too): the owner publishes what was approved, or revises it and blocks
// the step again, which makes a new item.
func AnswerStepCtl(c proto.PlanAnswerCtl, unblocked *bool) func(*taskgraph.Graph) error {
	id := c.Step
	para := planfile.AnswerPrefix + collapseBlank(c.Line)
	return func(pl *taskgraph.Graph) error {
		*unblocked = false
		n := pl.Get(id)
		if n == nil {
			return fmt.Errorf("no step %s", id)
		}
		if !strings.Contains(n.Details, para) {
			n.Details = strings.TrimSpace(strings.TrimSpace(n.Details) + "\n\n" + para)
		}
		outbox := planfile.Outbox(n) != ""
		for _, k := range planfile.AskFields { // answered: the ask is done, its answer in the body
			if !(outbox && k == planfile.MetaWhy) {
				planfile.SetMeta(n, k, "")
			}
		}
		if !outbox { // a clarify's
			for _, k := range []string{planfile.MetaKind, planfile.MetaReadings, planfile.MetaDecides, planfile.MetaInReplyTo} {
				planfile.SetMeta(n, k, "")
			}
		}
		if n.Status != taskgraph.Blocked {
			return nil
		}
		if by := strings.TrimSpace(c.BlockedBy); by != "" {
			planfile.SetMeta(n, planfile.MetaBlockedBy, by)
			planfile.SetMeta(n, planfile.MetaReadyWhen, strings.TrimSpace(c.ReadyWhen))
			n.Why = "waiting on " + by + "'s answer"
			return nil
		}
		if err := planfile.SetStatus(pl, id, taskgraph.Todo, ""); err != nil {
			return err
		}
		n = pl.Get(id)
		planfile.SetMeta(n, planfile.MetaBlockedBy, "")
		planfile.SetMeta(n, planfile.MetaReadyWhen, "")
		*unblocked = true
		return nil
	}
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

// AskedText is a kept ask's answer to its asker.
func AskedText(ask Ask, id string) string {
	what := map[string]string{AskChoose: fmt.Sprintf("%d options", len(ask.Options)), AskApprove: "a document to approve",
		AskOutbox: "an outbox item to approve", AskClarify: fmt.Sprintf("%d readings", len(ask.Options))}[ask.Kind]
	switch {
	case ask.Kind == AskChoose && len(ask.Picks) > 0:
		what = fmt.Sprintf("%d images to choose from", len(ask.Picks))
	case ask.Kind == AskClarify && len(ask.Options) == 0:
		what = "their words"
	}
	return fmt.Sprintf("Asked the person on step %s (%s: %s). Step %s is [!] blocked by you until they answer; the ask waits in their Asks inbox, so do not wait for it. "+
		"Go on with the other ready steps. The answer arrives as a message (\"[plan ask] step %s: …\"), is recorded in the step's body, and the step is unblocked then.",
		id, ask.Kind, what, id, id)
}

// StepAsk is step n's ask as its fields hold it (an ask: line, or an
// outbox item), as the person is shown it; ws is the plan's folder (a
// relative doc or pick is its), roots where the files may be.
func StepAsk(n *taskgraph.Node, ws string, roots []string) (Ask, error) {
	var a Ask
	var err error
	if mode := planfile.Outbox(n); mode != "" {
		a, err = OutboxAsk(n)
	} else {
		o := AskOpts{Step: n.ID, Question: planfile.Ask(n), Options: planfile.List(planfile.Meta(n, planfile.MetaOptions)),
			Recommend: planfile.Meta(n, planfile.MetaRecommend), Doc: planfile.Meta(n, planfile.MetaDoc),
			Picks: planfile.List(planfile.Meta(n, planfile.MetaPicks)), Why: planfile.Meta(n, planfile.MetaWhy),
			Kind: planfile.Meta(n, planfile.MetaKind), Readings: planfile.Readings(planfile.Meta(n, planfile.MetaReadings)),
			Decides: planfile.Meta(n, planfile.MetaDecides), InReplyTo: planfile.Meta(n, planfile.MetaInReplyTo)}
		a, err = BuildAsk(o, strings.Join(strings.Fields(o.Question), " "), ws, roots)
	}
	if err == nil {
		a.Step, a.StepTitle = n.ID, n.Title
	}
	return a, err
}

// OutboxAsk is step n's outbox item as its ask: the item, its why, and
// a question in plain words ("Send to #eng?", "Publish <link> to
// github o/r?").
func OutboxAsk(n *taskgraph.Node) (Ask, error) {
	if ps := planfile.OutboxProblems(n); len(ps) > 0 {
		return Ask{}, errors.New(ps[0])
	}
	it := &proto.OutboxItem{Mode: planfile.Outbox(n), To: planfile.Meta(n, planfile.MetaTo), InReplyTo: planfile.Meta(n, planfile.MetaInReplyTo),
		Link: planfile.Meta(n, planfile.MetaLink), Version: planfile.Meta(n, planfile.MetaVersion)}
	q := "Send to " + it.To + "?"
	if it.Mode == planfile.ModeText {
		it.Text, _ = planfile.OutboxText(n)
		it.Text = strings.TrimSpace(it.Text)
	} else {
		q = "Publish " + it.Link + " to " + it.To + "?"
	}
	if len(it.Text) > AskDocMax {
		return Ask{}, fmt.Errorf("the outbox text is larger than %d KiB", AskDocMax>>10)
	}
	return Ask{Kind: AskOutbox, Question: q, Why: planfile.Meta(n, planfile.MetaWhy), Outbox: it}, nil
}
