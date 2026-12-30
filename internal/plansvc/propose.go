package plansvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Proposals (docs/plan-format.md "Proposals"; docs/modes-plan.md "What
// the harness enforces", Carl 2026-12-17): the approval of artifacts for a
// use, made with one tool call. propose(artifacts, use, why) adds a step
// of its own to the session's plan, [!] blocked by you, which the host
// keeps as an approve ask carrying the artifacts, and answers at once with
// the proposal's id (its ask's) and "pending". A session with no plan gets
// one: the proposal is its first step. The answer arrives as a message
// like any ask's: approved (the step done), rejected (the step dropped),
// or discussed in the chat. The approval covers the proposal whole.
//
// The approval is the person's alone, and the host keeps it (Asks
// decided), outside anything the agent writes:
//   - no tool answers an ask; propose only asks, and a sub-agent cannot;
//   - an edit of the plan file may not touch a proposal's step (edit.go
//     proposalGuard): its fields, its body and its status are dun's;
//   - the answer comes only through the host's answer path (the desk, an
//     ACP client's request_permission through dun-acp), and dund refuses
//     one from inside a session (dund planasks.go);
//   - the message that says "approved" is only a message: the record is
//     the host's, and Status answers from it, bound to the artifacts as
//     proposed (a changed one is "changed since proposed").
//
// Nothing here knows what a use is: the outbox is a prompt rule on when to
// propose (strategies.go).

// ProposeOpts is one proposal, as the tool takes it: its artifacts (each
// a link and its version there, a real draft; or a text, named or not),
// their use, and why.
type ProposeOpts struct {
	Artifacts []proto.Artifact
	Use, Why  string
	// The briefing (docs/asks.md): what is proposed in two lines, and
	// what could go wrong once it is approved.
	TLDR, Risks string
	// Subject is what the proposal is for (proto.AskSubject), nil none:
	// dund checks it at the ask and keeps it on its decision.
	Subject *proto.AskSubject
}

// ProposalDoneWhen is a proposal step's done when: dun closes it on the
// person's answer.
const ProposalDoneWhen = "the person answers the proposal"

// ProposalArtifactsMax is the most artifacts one proposal carries.
const ProposalArtifactsMax = 16

// proposalTitleMax is the most runes of a proposal step's title.
const proposalTitleMax = 72

// Check is what is wrong with o, in the tool's words (nil nothing). The
// texts together are at most AskDocMax.
func (o ProposeOpts) Check() error {
	var errs []error
	if len(o.Artifacts) == 0 {
		errs = append(errs, errors.New("propose needs at least one artifact: {link, version} (a real draft) or {text, name?}"))
	}
	if len(o.Artifacts) > ProposalArtifactsMax {
		errs = append(errs, fmt.Errorf("propose takes at most %d artifacts (it has %d)", ProposalArtifactsMax, len(o.Artifacts)))
	}
	total := 0
	for i, a := range o.Artifacts {
		link, text := strings.TrimSpace(a.Link), strings.TrimSpace(a.Text)
		at := fmt.Sprintf("artifact %d: ", i+1)
		switch {
		case link == "" && text == "":
			errs = append(errs, errors.New(at+"a {link, version} or a {text}"))
		case link != "" && text != "":
			errs = append(errs, errors.New(at+"a {link, version} or a {text}, not both"))
		case link != "":
			if u, err := url.Parse(link); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ContainsAny(link, " \t\n;·") {
				errs = append(errs, fmt.Errorf("%slink %q is not a URL (https://…)", at, link))
			}
			if v := strings.TrimSpace(a.Version); v == "" || strings.ContainsAny(v, " \t\n;·") {
				errs = append(errs, errors.New(at+"a link needs its version there, one word: a PR's head sha, a page's version, a hash of a mail draft's text"))
			}
			if a.Name != "" {
				errs = append(errs, errors.New(at+"a link is named by itself: name is a text's"))
			}
			if strings.TrimSpace(a.Mime) != "" {
				errs = append(errs, errors.New(at+"mime is a text's: a link has none"))
			}
		default:
			total += len(text)
			if strings.ContainsAny(a.Name, ";·\n") {
				errs = append(errs, errors.New(at+"a name is one line, without ; or ·"))
			}
			if hasFenceLine(text, "```") && hasFenceLine(text, "~~~") {
				errs = append(errs, errors.New(at+"the text has both ``` and ~~~ fence lines: it cannot be kept as one block"))
			}
			if strings.TrimSpace(a.Version) != "" {
				errs = append(errs, errors.New(at+"version is a link's: a text has none"))
			}
			if m := strings.TrimSpace(a.Mime); m != "" && !mimeRE.MatchString(textMime(m)) {
				errs = append(errs, fmt.Errorf("%smime %q is not a MIME type: text/markdown, text/html, text/plain", at, m))
			}
		}
	}
	if total > AskDocMax {
		errs = append(errs, fmt.Errorf("the artifacts' texts are %d KiB together, more than %d KiB: link a draft instead, or propose less", total>>10, AskDocMax>>10))
	}
	if strings.TrimSpace(o.Use) == "" {
		errs = append(errs, errors.New("propose needs use: what will be done with it (where, in reply to what)"))
	}
	if strings.TrimSpace(o.Why) == "" {
		errs = append(errs, errors.New("propose needs why: one line"))
	}
	if msg := CheckProposalBrief(proto.Brief{TLDR: o.TLDR, Risks: o.Risks}); msg != "" {
		errs = append(errs, errors.New(msg))
	}
	return errors.Join(errs...)
}

// hasFenceLine: a line of text starts with fence.
func hasFenceLine(text, fence string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), fence) {
			return true
		}
	}
	return false
}

// oneLine is s on one line: its whitespace runs one space, its "·" (the
// file's field separator) a comma.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "·", ",")), " ")
}

// ProposalStep is the edit that adds proposal o (checked) as a new step,
// [!] blocked by you with its fields; *id is the step's id.
func ProposalStep(o ProposeOpts, id *string) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		if d := DuplicateOf(g, o, ""); d != nil {
			return dupErr(d)
		}
		use := oneLine(o.Use)
		as := planArtifacts(o.Artifacts)
		n, err := planfile.Add(g, proposalTitle(use), "", nil, ProposalDoneWhen, "", planfile.ProposeBody(as))
		if err != nil {
			return err
		}
		*id = n.ID
		if err := planfile.SetStatus(g, n.ID, taskgraph.Blocked, "waiting on the person's approval"); err != nil {
			return err
		}
		n = g.Get(n.ID)
		planfile.SetMeta(n, planfile.MetaBlockedBy, proto.PlanOwnerOf)
		planfile.SetMeta(n, planfile.MetaReadyWhen, AskReadyWhen)
		planfile.SetMeta(n, planfile.MetaPropose, planfile.ProposeLine(as))
		planfile.SetMeta(n, planfile.MetaUse, use)
		planfile.SetMeta(n, planfile.MetaWhy, oneLine(o.Why))
		planfile.SetMeta(n, planfile.MetaTLDR, oneLine(o.TLDR))
		planfile.SetMeta(n, planfile.MetaRisks, oneLine(o.Risks))
		if ps := planfile.MoreAskProblems(n); len(ps) > 0 {
			return errors.New(ps[0])
		}
		return nil
	}
}

// mimeRE is a MIME type without parameters, as a text artifact's mime.
var mimeRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*/[a-z0-9][a-z0-9.+-]*$`)

// mimeByExt are the MIME types a text's name's extension gives
// (docs/plan-format.md "Proposals"): the kinds the desk draws, and plain.
var mimeByExt = map[string]string{
	"md": "text/markdown", "markdown": "text/markdown",
	"html": "text/html", "htm": "text/html",
	"svg": "image/svg+xml", "txt": "text/plain",
}

// textMime is mime lowercased, without its parameters.
func textMime(mime string) string {
	m, _, _ := strings.Cut(mime, ";")
	return strings.ToLower(strings.TrimSpace(m))
}

// TextMime is a text artifact's MIME type as kept: mime as given
// (lowercased, no parameters), else the one its name's extension gives,
// else "" (the desk sniffs: desk/src/artifact/kind.ts).
func TextMime(name, mime string) string {
	if m := textMime(mime); m != "" {
		return m
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(name))), ".")
	return mimeByExt[ext]
}

// proposalTitle is a proposal step's title for its use.
func proposalTitle(use string) string {
	title := "Proposal: " + use
	if r := []rune(title); len(r) > proposalTitleMax {
		title = strings.TrimSpace(string(r[:proposalTitleMax-1])) + "…"
	}
	return title
}

// planArtifacts are as, as the plan file keeps them.
func planArtifacts(in []proto.Artifact) []planfile.Artifact {
	var as []planfile.Artifact
	for _, a := range in {
		if l := strings.TrimSpace(a.Link); l != "" {
			as = append(as, planfile.Artifact{Link: l, Version: strings.TrimSpace(a.Version)})
		} else {
			as = append(as, planfile.Artifact{Name: oneLine(a.Name), Text: strings.TrimSpace(a.Text), Mime: TextMime(a.Name, a.Mime)})
		}
	}
	return as
}

// ProposalAsk is step n's proposal as its ask: an approve with the
// artifacts and their use, the use as the question.
func ProposalAsk(n *taskgraph.Node) (Ask, error) {
	if ps := planfile.MoreAskProblems(n); len(ps) > 0 {
		return Ask{}, errors.New(ps[0])
	}
	as, err := planfile.Artifacts(n)
	if err != nil {
		return Ask{}, err
	}
	total := 0
	var out []proto.Artifact
	for _, a := range as {
		total += len(a.Text)
		out = append(out, proto.Artifact{Name: a.Name, Link: a.Link, Version: a.Version, Text: a.Text, Mime: a.Mime})
	}
	if total > AskDocMax {
		return Ask{}, fmt.Errorf("the proposal's texts are larger than %d KiB together", AskDocMax>>10)
	}
	use := strings.Join(strings.Fields(planfile.Use(n)), " ")
	why := planfile.Meta(n, planfile.MetaWhy)
	a := Ask{Kind: AskApprove, Question: use, Why: why, Use: use, Artifacts: out}
	a.Brief = CleanBrief(proto.Brief{TLDR: planfile.Meta(n, planfile.MetaTLDR), Risks: planfile.Risks(n), Why: why,
		Links: linksOf(out), Files: planfile.List(planfile.Meta(n, planfile.MetaSee))})
	return a, nil
}

// ArtifactsLine is a proposal's artifacts in words, one line: "the draft
// <link> at <version>, the text reply, text 2".
func ArtifactsLine(as []proto.Artifact) string {
	var parts []string
	for i, a := range as {
		switch {
		case a.Link != "":
			parts = append(parts, "the draft "+a.Link+" at version "+a.Version)
		case a.Name != "":
			parts = append(parts, "the text "+a.Name)
		default:
			parts = append(parts, a.Label(i))
		}
	}
	return strings.Join(parts, ", ")
}

// Print is an artifact as an approval binds it: a link at its version, or
// a text's sha256 (its line ends and the space around them evened).
func Print(a proto.Artifact) string {
	if a.Link != "" {
		return "link " + strings.TrimSpace(a.Link) + " " + strings.ToLower(strings.TrimSpace(a.Version))
	}
	sum := sha256.Sum256([]byte(normText(a.Text)))
	return "text " + hex.EncodeToString(sum[:])
}

// normText is s with its line ends and the space around them evened.
func normText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// Uncovered are the artifacts of now that approved does not cover, each
// by its label: a link not approved, or not at an approved version (a
// short sha, 7 characters or more, is the start of the full one); a text
// not word for word an approved one.
func Uncovered(approved, now []proto.Artifact) []string {
	var out []string
	for i, a := range now {
		ok := false
		for _, b := range approved {
			if a.Link != "" && b.Link == strings.TrimSpace(a.Link) && sameVersion(a.Version, b.Version) ||
				a.Link == "" && b.Link == "" && Print(a) == Print(b) {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, a.Label(i))
		}
	}
	return out
}

// sameVersion: two versions name the same one: equal (case and space
// ignored), or a short sha (7 characters or more) the start of the other.
func sameVersion(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	switch {
	case a == "" || b == "":
		return false
	case a == b:
		return true
	}
	return len(a) >= 7 && len(b) >= 7 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

// Propose adds proposal o to plan id (by's) and keeps its ask: the
// proposal's id and pending. A plan with no goal gets one.
func (s *Service) Propose(ctx context.Context, id, by string, o ProposeOpts) (proto.Proposed, error) {
	if s.Asks == nil {
		return proto.Proposed{}, errors.New("propose needs an ask store, and this host has none")
	}
	if err := o.Check(); err != nil {
		return proto.Proposed{}, err
	}
	p := storePlan{s: s, id: id, by: by, verb: "propose"}
	var step, goal string
	var n taskgraph.Node
	edit := ProposalStep(o, &step)
	err := p.editData(ctx, func(g *taskgraph.Graph) error {
		if g.Goal == "" {
			g.Goal = ProposalsGoal
		}
		return edit(g)
	}, func(d *Data) {
		// Kept as asked now, so a save of the file meanwhile does not
		// keep it again under a new id.
		sn := d.Graph.Get(step)
		n, goal = *sn, d.Graph.Goal
		if d.Asked == nil {
			d.Asked = map[string]string{}
		}
		d.Asked[step] = planfile.AskKey(sn)
	})
	if err != nil {
		return proto.Proposed{}, NameDup(err, func(step string) string { return s.proposalID(id, step) })
	}
	ask, err := ProposalAsk(&n)
	if err == nil {
		ask.Step, ask.StepTitle, ask.Goal, ask.Node = step, n.Title, goal, true
		var aid string
		if aid, err = s.Asks.KeepAsk(ctx, id, ask); err == nil {
			return proto.Proposed{ID: aid, Status: proto.ProposalPending, Step: step}, nil
		}
	}
	_ = p.Edit(context.Background(), func(g *taskgraph.Graph) error {
		return planfile.SetStatus(g, step, taskgraph.Dropped, "the proposal was not kept")
	})
	return proto.Proposed{}, fmt.Errorf("propose: the proposal was not kept: %w", err)
}

// proposalID is the id of plan id's open proposal on step ("" none, or
// a host whose asks are not an Asks).
func (s *Service) proposalID(id, step string) string {
	as, ok := s.Asks.(*Asks)
	if !ok {
		return ""
	}
	for _, r := range as.All() {
		if r.Session == id && r.Step == step && len(r.Artifacts) > 0 {
			return r.ID
		}
	}
	return ""
}

// linksOf are the artifacts' links.
func linksOf(as []proto.Artifact) []string {
	var out []string
	for _, a := range as {
		if a.Link != "" {
			out = append(out, a.Link)
		}
	}
	return out
}
