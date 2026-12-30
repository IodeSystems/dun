package acp

import (
	"context"
	"strconv"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"
)

// dun's questions (docs/acp.md, "Questions"). One with options to pick one
// of — the file-access question (harness/fileaccess.go), or an ask_user
// with one answer — is a session/request_permission: an option per answer,
// the chosen one sent back as the answer. A multiple-choice question, one
// with no options, or one the editor could not ask, is shown as the agent's
// text, and the next prompt is its answer. An editor that advertises
// elicitation.form gets every question as a form instead (elicit.go).
//
// What waits on the person goes by urgency (Carl 2026-12-07,
// i_1m92ax8046wc7yxanm0hjs): a permission first; then a question, as a form
// or text; then a plan node waiting on the person, a passive entry and a
// note at the turn's end (convert.go, turns.go). The one permission dun
// asks is the file-access allow question (fileperm.IsAllow). From
// 2026-12-07 to 2026-12-10 an editor with forms got it as the editor's own
// permission request, a reason form after a no, and a scope field on the
// form after a yes: three screens, the scope picked twice, and "this
// project" only on the last. Now it is a form like any question (Carl
// 2026-12-10, approved as a mockup): yes at a scope or no, and a reason;
// then how much. An editor without forms gets the permission request
// (permOptions).

// onAsk asks a question once (the ask event and turn_state both carry it).
func (s *session) onAsk(a *proto.Ask) {
	if modelperm.IsApproval(a.Options) && len(a.Fields) == 0 && a.AskID != "" {
		s.onMoveAsk(a)
		return
	}
	s.mu.Lock()
	s.stateN++ // a question is open: a settle check from before is off
	s.open = a
	// The same question again (ask and turn_state both carry it) is not
	// raised twice. After the engine's stop suspended the turn (done
	// suspended) the new engine asks it again, with the same ask_id: one
	// still open (a form or request pending, or shown as text) is kept, one
	// answered since is left to its answer, and one the bridge dropped is
	// raised again.
	held := s.perm == a.AskID || (s.ask != nil && s.ask.AskID == a.AskID)
	again := s.suspended
	s.suspended = false
	// Answered in the gap (the form's answer went in after the stop, before
	// the new engine asked again): the answer is on its way to the new
	// engine (dund enqueue), so a second form would only be withdrawn
	// when it lands (Carl 2026-12-18: one form throughout).
	answered := a.AskID != "" && a.AskID == s.answeredAsk
	if a.AskID != "" && a.AskID == s.lastAsk && (held || !again || answered) {
		s.mu.Unlock()
		return
	}
	s.lastAsk, s.askCall = a.AskID, a.CallID
	s.askSeq++
	seq := s.askSeq
	form := s.caps.form
	s.mu.Unlock()
	if len(a.Fields) > 0 { // a form (/login's): never text (form.go)
		s.askForm(a, form)
		return
	}
	if !form && (a.Multi || len(a.Options) == 0) {
		s.askText(a)
		return
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.perm, s.permOf, s.permStop = a.AskID, a, stop
	s.mu.Unlock()
	if form {
		go s.elicit(ctx, stop, a, seq)
		return
	}
	go s.permission(ctx, stop, a)
}

// onMoveAsk raises a model approval once, in its own entry (moveForms):
// it may stay open past its turn and beside the turn's questions.
func (s *session) onMoveAsk(a *proto.Ask) {
	s.mu.Lock()
	if _, open := s.moveForms[a.AskID]; open {
		s.mu.Unlock()
		return
	}
	if s.moveForms == nil {
		s.moveForms = map[string]context.CancelFunc{}
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.moveForms[a.AskID] = stop
	s.askSeq++
	seq := s.askSeq
	form := s.caps.form
	s.mu.Unlock()
	if form {
		go s.elicit(ctx, stop, a, seq)
		return
	}
	go s.permission(ctx, stop, a)
}

func (s *session) permission(ctx context.Context, stop context.CancelFunc, a *proto.Ask) {
	defer stop()
	resp, err := s.peer.RequestPermission(ctx, permissionRequest(s.id, a))
	defer func() {
		s.mu.Lock()
		if s.perm == a.AskID && s.permOf == a {
			s.perm, s.permOf, s.permStop = "", nil, nil
		}
		s.mu.Unlock()
		observed(s, "permission")
	}()
	switch {
	case ctx.Err() != nil:
		return // answered elsewhere, or the turn ended
	case err != nil:
		s.log.Info("acp: request_permission failed; asking as text", "session", s.id, "err", err)
		s.askText(a)
		return
	case resp.Outcome.Selected != nil:
		s.presence() // the person picked
		if a.Skip && resp.Outcome.Selected.OptionId == skipOptionID {
			_ = s.send("", &proto.Answer{AskID: a.AskID, Skip: true})
			return
		}
		v, ok := permAnswer(a, resp.Outcome.Selected.OptionId)
		if !ok {
			s.askText(a)
			return
		}
		_ = s.send("", &proto.Answer{Value: v, AskID: a.AskID})
	}
	// Cancelled: the editor cancels the turn too (session/cancel), and the
	// interrupt ends the question.
}

// permissionRequest is the question as ACP's: the tool call it belongs to
// (the call that asked; an ask_user's own), an option per answer, by index.
func permissionRequest(session string, a *proto.Ask) sdk.RequestPermissionRequest {
	id := a.CallID
	if id == "" {
		id = "ask-" + a.AskID
	}
	r := sdk.RequestPermissionRequest{
		SessionId: sdk.SessionId(session),
		ToolCall: sdk.ToolCallUpdate{
			ToolCallId: sdk.ToolCallId(id),
			Title:      sdk.PatchSet(a.Question),
		},
	}
	for _, o := range permOptions(a) {
		r.Options = append(r.Options, o.PermissionOption)
	}
	return r
}

// permOption is an ACP option and the answer it sends.
type permOption struct {
	sdk.PermissionOption
	value string
}

// permOptions is a's options as ACP's, each id its answer's index. The
// allow question, asked so only by an editor without forms, is three, one
// per kind (Carl 2026-12-09): IntelliJ collapses options by kind, and of
// "yes, project" and "yes, global", both allow_always, sent project for
// global. Allow once is session, allow always global; project needs the
// form. Each label reads action, duration, scope (Carl 2026-12-09), and
// the primary action is on the right (Carl 2026-12-10): deny, always, now.
func permOptions(a *proto.Ask) []permOption {
	opt := func(i int, name string, kind sdk.PermissionOptionKind) permOption {
		return permOption{sdk.PermissionOption{OptionId: sdk.PermissionOptionId(strconv.Itoa(i)), Name: name, Kind: kind}, a.Options[i]}
	}
	if fileperm.IsAllow(a.Options) { // session, project, global, no
		return []permOption{
			opt(3, "Deny", sdk.PermissionOptionKindRejectOnce),
			opt(2, "Allow always (every project)", sdk.PermissionOptionKindAllowAlways),
			opt(0, "Allow for now (this session)", sdk.PermissionOptionKindAllowOnce),
		}
	}
	if modelperm.IsApproval(a.Options) { // once, session, deny (harness/modelgate.go)
		// A model approval: a kind each, primary on the right as the
		// allow question's: deny, for this session, once.
		return []permOption{
			opt(2, modelperm.Deny, sdk.PermissionOptionKindRejectOnce),
			opt(1, modelperm.AllowSession, sdk.PermissionOptionKindAllowAlways),
			opt(0, modelperm.AllowOnce, sdk.PermissionOptionKindAllowOnce),
		}
	}
	var out []permOption
	rejects := false
	for i, o := range a.Options {
		k := optionKind(o)
		rejects = rejects || k == sdk.PermissionOptionKindRejectOnce
		out = append(out, opt(i, o, k))
	}
	if a.Skip {
		// Skip, last (the desk's choice list ends with it). Its own kind
		// when a "no" has reject_once: an editor may collapse options by
		// kind.
		k := sdk.PermissionOptionKindRejectOnce
		if rejects {
			k = sdk.PermissionOptionKindRejectAlways
		}
		out = append(out, permOption{PermissionOption: sdk.PermissionOption{OptionId: skipOptionID, Name: "Skip", Kind: k}})
	}
	return out
}

// skipOptionID is the Skip option's id in a permission request.
const skipOptionID = sdk.PermissionOptionId("skip")

// permAnswer is the answer the option id sends; false for an id a's
// request did not offer.
func permAnswer(a *proto.Ask, id sdk.PermissionOptionId) (string, bool) {
	for _, o := range permOptions(a) {
		if o.OptionId == id {
			return o.value, true
		}
	}
	return "", false
}

// optionKind is an answer's ACP kind (the editor's button style), as
// fileperm reads its words.
func optionKind(o string) sdk.PermissionOptionKind {
	switch fileperm.OptionKind(o) {
	case fileperm.KindRejectOnce:
		return sdk.PermissionOptionKindRejectOnce
	case fileperm.KindAllowAlways:
		return sdk.PermissionOptionKindAllowAlways
	}
	return sdk.PermissionOptionKindAllowOnce
}

// askText shows the question as text; the next prompt answers it.
func (s *session) askText(a *proto.Ask) {
	var b strings.Builder
	b.WriteString("\n\n**dun asks:** " + a.Question + "\n")
	for _, o := range a.Options {
		b.WriteString("- " + o + "\n")
	}
	if a.Multi {
		b.WriteString("(one or more)\n")
	}
	b.WriteString("Your next message is the answer.\n")
	s.mu.Lock()
	s.ask = a
	s.mu.Unlock()
	s.text(b.String())
}

// onAnswered: the question was answered, here or by another client: a
// permission request or form still open for it is withdrawn.
func (s *session) onAnswered(a *proto.Answered) {
	s.mu.Lock()
	var stop context.CancelFunc
	if s.perm != "" && (a.AskID == "" || a.AskID == s.perm) {
		stop = s.permStop
	}
	if s.ask != nil && (a.AskID == "" || a.AskID == s.ask.AskID) {
		s.ask = nil
	}
	if s.open != nil && (a.AskID == "" || a.AskID == s.open.AskID) {
		s.open = nil
	}
	moveStop, move := s.moveForms[a.AskID]
	if move {
		delete(s.moveForms, a.AskID)
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	if move {
		moveStop()
	}
}
