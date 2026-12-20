package acpgw

// `dunctl ask` on the gateway's mcpx socket (docs/asks.md): a non-dun
// agent's ask, checked as dun's are (a briefing is required; a planned
// session raises it as a plan step), recorded in the gateway's ask
// store with its owner, and the agent told where it went. The ask does
// not wait: it waits in Waiting on you, and the answer arrives as a
// message (the desk's Plans/Asks read this store).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// mcpxAskParams are `dunctl ask`'s params (ctl.Verbs "ask"), as the
// harness's askParams.
type mcpxAskParams struct {
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Details     []string `json:"details"`
	Recommended []string `json:"recommended"`
	Multi       bool     `json:"multi"`
	Closed      bool     `json:"closed"`
	Timeout     string   `json:"timeout"`
	TLDR        string   `json:"tldr"`
	Pros        []string `json:"pros"`
	Cons        []string `json:"cons"`
	Risks       []string `json:"risks"`
	Why         string   `json:"why"`
	Links       []string `json:"links"`
	Files       []string `json:"files"`
}

func (p mcpxAskParams) brief() proto.Brief {
	at := func(xs []string, i int) string {
		if i < len(xs) {
			return xs[i]
		}
		return ""
	}
	b := proto.Brief{TLDR: p.TLDR, Why: p.Why, Links: p.Links, Files: p.Files}
	if len(p.Recommended) > 0 {
		b.Recommend = p.Recommended[0]
	}
	for i, o := range p.Options {
		bo := proto.BriefOption{Label: o, Pros: at(p.Pros, i), Cons: at(p.Cons, i), Risks: at(p.Risks, i)}
		mcpxDetailBrief(at(p.Details, i), &bo)
		b.Options = append(b.Options, bo)
	}
	return b
}

func mcpxDetailBrief(detail string, bo *proto.BriefOption) {
	for _, part := range strings.Split(detail, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), ":")
		v = strings.TrimSpace(v)
		if !ok || v == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "pro", "pros":
			if bo.Pros == "" {
				bo.Pros = v
			}
		case "con", "cons":
			if bo.Cons == "" {
				bo.Cons = v
			}
		case "risk", "risks":
			if bo.Risks == "" {
				bo.Risks = v
			}
		}
	}
}

var mcpxAskWording = strings.NewReplacer("ask_user", "dunctl ask", "`recommended`", "--recommend", "`details`", "--detail",
	"`tldr`", "--tldr", "`pros`", "--pros", "`cons`", "--cons", "`risks`", "--risks", "`why`", "--why", "`link`", "--link", "`file`", "--file", "`files`", "--file")

// askHandler is the mcpx socket's "ask" method.
func (h *mcpxHub) askHandler(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
	b, _ := c.Ref.(*mcpxBinding)
	if b == nil {
		return nil, &ctl.Error{Message: "not allowed", Code: ctl.CodeNotAllowed}
	}
	sid, cwd := b.get()
	if sid == "" {
		return nil, errors.New("no session for this token: dunctl ask from a session's bash")
	}
	if h.tasks == nil || !h.tasks.enabled() || h.tasks.asks == nil {
		return nil, errors.New("this gateway keeps no asks: it has no home for its ask store")
	}
	var p mcpxAskParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &ctl.Error{Message: "params: " + err.Error(), Code: ctl.CodeBadRequest}
	}
	planID := h.tasks.planOf(b.agent, sid)
	// A planned session raises the ask as a plan step: refuse before
	// checking the briefing, so the agent hears the route, not the form.
	if v := h.tasks.view(planID); v.Graph != nil && len(v.Graph.Nodes) > 0 && !plansvc.AskRootOf(v.Graph, h.tasks.rootStep(planID)) {
		return nil, errors.New("in a planned session, `dunctl ask` does not reach the person directly: " +
			"raise it as a plan step (an ask step, in this form) in the session's plan, and go on with what needs no answer:\n" +
			plansvc.AskStepForm + "\nNo ask was recorded.")
	}
	if msg := plansvc.CheckChoice(p.Question, p.Options, p.Details, p.Multi, p.Recommended); msg != "" {
		return nil, errors.New(mcpxAskWording.Replace(msg))
	}
	if msg := plansvc.CheckBrief(p.Options, p.Multi, p.brief()); msg != "" {
		return nil, errors.New(mcpxAskWording.Replace(msg))
	}
	q := strings.TrimSpace(p.Question)
	step := ""
	if v := h.tasks.view(planID); v.Graph != nil && len(v.Graph.Nodes) > 0 && plansvc.AskRootOf(v.Graph, h.tasks.rootStep(planID)) {
		step = plansvc.OwnedRoot(h.tasks.rootStep(planID), v.Graph) // an ask step's owner: the ask is on its root
	}
	kind := proto.AskChoose
	if len(p.Options) == 0 {
		kind = proto.AskClarify
	}
	opts := make([]proto.StepAskOption, 0, len(p.Options))
	for i, o := range p.Options {
		opt := proto.StepAskOption{Label: o}
		if i < len(p.Details) {
			opt.Detail = strings.Join(strings.Fields(p.Details[i]), " ")
		}
		opts = append(opts, opt)
	}
	ask := proto.StepAsk{
		Session:  planID,
		Step:     step,
		Kind:     kind,
		Question: q,
		Options:  opts,
		Recommend: func() string {
			if len(p.Recommended) > 0 {
				return p.Recommended[0]
			}
			return ""
		}(),
		Why:   strings.TrimSpace(p.Why),
		Brief: plansvc.CleanBrief(p.brief()),
		Owner: &proto.AskOwner{Session: sid, Plan: h.tasks.planPath(planID), Step: step},
		At:    time.Now().UTC().Format(time.RFC3339),
	}
	if cwd != "" {
		ask.Roots = plansvc.Roots(cwd)
	}
	kept := h.tasks.asks.Put("", ask)
	return ctl.Text{Text: fmt.Sprintf(
		"Asked the person: recorded as ask %s in the gateway's Waiting on you queue, owned by %s's session %s (plan %s). "+
			"Do not wait for it and do not ask it again: go on with what needs no answer. The answer arrives as a message, with what they decided.",
		kept.ID, b.agent, sid, planID)}, nil
}
