package acp

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/proto"
)

// dun's questions as elicitation/create forms (docs/acp.md, "Questions"),
// for an editor that advertises elicitation.form. Every ask is one form:
//
//   - "answer": the options as a select (an enum string), several to check
//     (an array of the enum) for a multiple-choice question, or a text field
//     when there are no options; the recommended one(s) are its default;
//   - "other": a text field for the person's own words, when the question
//     has options and takes other answers (not NoCustom). Its _meta is the
//     one JetBrains Air's own agent puts on such a field (an Air debug
//     bundle, 2026-11-24), so Air shows it as the custom answer;
//   - "scope": on the question after a yes to the file-access permission
//     (fileperm.IsFollowup), session, project or global, the permission's
//     scope its default (Carl 2026-12-09; permOptions, ask.go).
//
// accept sends the answer (other wins over the select; a select's value
// that is none of its options is typed words, taken as other when the
// question takes them; for multiple choice the checked ones and the words,
// joined ", " as the TUI joins them; a scope that differs from the
// permission's goes after it, fileperm.WithScope);
// decline sends the question's "no" option when it has one; cancel, decline
// with no "no", or an empty accept leaves the question open as text, the
// next prompt its answer (the TUI's esc parks a question the same way).

const (
	fieldAnswer = "answer"
	fieldOther  = "other"
	fieldScope  = "scope"
)

var scopes = []string{fileperm.ScopeSession, fileperm.ScopeProject, fileperm.ScopeGlobal}

// customAnswerMeta marks the free-text field as the custom answer: the keys
// JetBrains Air's own agent sends.
var customAnswerMeta = sdk.Meta{
	"_askUserQuestionCustomAnswer": json.RawMessage(`true`),
	"jetbrains":                    json.RawMessage(`{"air":{"customAnswer":true}}`),
}

func ptr[T any](v T) *T { return &v }

// elicitRequest is the question as a form, on the tool call that asked;
// with a scope field defaulting to grantScope when it is not "".
func elicitRequest(session string, a *proto.Ask, grantScope string) sdk.CreateElicitationRequest {
	scope := &sdk.ElicitationSessionScope{SessionId: sdk.SessionId(session)}
	if a.CallID != "" {
		scope.ToolCallId = ptr(sdk.ToolCallId(a.CallID))
	}
	props := map[string]sdk.ElicitationPropertySchema{}
	var required []string
	custom := len(a.Options) > 0 && !a.NoCustom
	switch {
	case len(a.Options) == 0:
		props[fieldAnswer] = sdk.ElicitationPropertySchema{String: &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr("Answer")}}
		required = []string{fieldAnswer}
	case a.Multi:
		arr := &sdk.ElicitationPropertySchemaArray{Type: "array", Title: ptr("Choose one or more"),
			Items: sdk.MultiSelectItems{String: &sdk.MultiSelectItemsString{Type: "string", Enum: a.Options}}}
		if len(a.RecommendedAll) > 0 {
			arr.Default = a.RecommendedAll
		}
		props[fieldAnswer] = sdk.ElicitationPropertySchema{Array: arr}
	default:
		str := &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr("Choose one"), Enum: a.Options}
		if a.Recommended != "" && slices.Contains(a.Options, a.Recommended) {
			str.Default = ptr(a.Recommended)
		}
		props[fieldAnswer] = sdk.ElicitationPropertySchema{String: str}
	}
	if custom {
		props[fieldOther] = sdk.ElicitationPropertySchema{String: &sdk.ElicitationPropertySchemaString{
			Type: "string", Title: ptr("Other"), Description: ptr("Your own answer, in place of the choices"), Meta: customAnswerMeta}}
	} else if len(a.Options) > 0 {
		required = []string{fieldAnswer}
	}
	if grantScope != "" {
		props[fieldScope] = sdk.ElicitationPropertySchema{String: &sdk.ElicitationPropertySchemaString{
			Type: "string", Title: ptr("Scope"), Description: ptr("Session: this session. Project: this project. Global: every project."),
			Enum: scopes, Default: ptr(grantScope)}}
	}
	return sdk.CreateElicitationRequest{Form: &sdk.CreateElicitationForm{
		Mode:    "form",
		Message: a.Question,
		Session: scope,
		RequestedSchema: sdk.ElicitationSchema{
			Type:       sdk.ElicitationSchemaTypeObject,
			Title:      ptr("dun asks"),
			Properties: props,
			Required:   required,
		},
	}}
}

// elicitAnswer is the answer an accepted form gives; "" when it gives none
// the question takes. scope is the scope field's default ("" for none): a
// pick that differs goes with the answer.
func elicitAnswer(a *proto.Ask, content map[string]sdk.ElicitationContentValue, scope string) string {
	v := formAnswer(a, content)
	if sc := contentStr(content, fieldScope); v != "" && scope != "" && sc != scope && slices.Contains(scopes, sc) {
		return fileperm.WithScope(v, sc)
	}
	return v
}

func contentStr(content map[string]sdk.ElicitationContentValue, k string) string {
	if v, ok := content[k]; ok && v.String != nil {
		return strings.TrimSpace(string(*v.String))
	}
	return ""
}

// formAnswer is elicitAnswer's answer before the scope. A value in the
// select that is none of its options is typed words: an editor may put a
// custom answer there, not in other (Carl 2026-12-09, IntelliJ: a typed
// directory was dropped and the default opened). It is the answer when the
// question takes words; other still wins.
func formAnswer(a *proto.Ask, content map[string]sdk.ElicitationContentValue) string {
	custom := !a.NoCustom || len(a.Options) == 0
	other := ""
	if custom {
		other = contentStr(content, fieldOther)
	}
	if a.Multi && len(a.Options) > 0 {
		var picked []string
		if v, ok := content[fieldAnswer]; ok && v.StringArray != nil {
			for _, o := range *v.StringArray {
				if o = strings.TrimSpace(o); o != "" && (custom || slices.Contains(a.Options, o)) {
					picked = append(picked, o)
				}
			}
		}
		if other != "" {
			picked = append(picked, other)
		}
		return strings.Join(picked, ", ")
	}
	if other != "" {
		return other
	}
	v := contentStr(content, fieldAnswer)
	if !custom && !slices.Contains(a.Options, v) {
		return ""
	}
	return v
}

// contentShape is an answer's keys for the trace, each with what its value
// was (an option, custom words, empty, another type), never the words.
func contentShape(a *proto.Ask, content map[string]sdk.ElicitationContentValue) string {
	kind := func(k, s string) string {
		switch {
		case s == "":
			return "empty"
		case k == fieldScope && slices.Contains(scopes, s), slices.Contains(a.Options, s):
			return "option"
		}
		return "custom"
	}
	var parts []string
	for k, v := range content {
		var d string
		switch {
		case v.String != nil:
			d = kind(k, strings.TrimSpace(string(*v.String)))
		case v.StringArray != nil:
			var ks []string
			for _, s := range *v.StringArray {
				ks = append(ks, kind(k, strings.TrimSpace(s)))
			}
			d = "[" + strings.Join(ks, " ") + "]"
		case v.Boolean != nil:
			d = "bool"
		case v.Integer != nil, v.Number != nil:
			d = "number"
		default:
			d = "null"
		}
		parts = append(parts, strconv.Quote(k)+":"+d)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// rejectOption is the question's "no" (optionKind's reject), or "".
func rejectOption(a *proto.Ask) string {
	for _, o := range a.Options {
		if optionKind(o) == sdk.PermissionOptionKindRejectOnce {
			return o
		}
	}
	return ""
}

// The reason form after a no to the file-access allow question, which is a
// session/request_permission (ask.go) and so has no field for the person's
// own words. Before 2026-12-07 that question was a form whose "other" field
// took them; this gives them back. It is one optional text field, scoped to
// the same tool call.
const fieldReason = "reason"

// reasonRequest is the form asking why the person said no to a.
func reasonRequest(session string, a *proto.Ask) sdk.CreateElicitationRequest {
	scope := &sdk.ElicitationSessionScope{SessionId: sdk.SessionId(session)}
	if a.CallID != "" {
		scope.ToolCallId = ptr(sdk.ToolCallId(a.CallID))
	}
	return sdk.CreateElicitationRequest{Form: &sdk.CreateElicitationForm{
		Mode:    "form",
		Message: "You said no to: " + a.Question,
		Session: scope,
		RequestedSchema: sdk.ElicitationSchema{
			Type:  sdk.ElicitationSchemaTypeObject,
			Title: ptr("dun asks"),
			Properties: map[string]sdk.ElicitationPropertySchema{
				fieldReason: {String: &sdk.ElicitationPropertySchemaString{Type: "string",
					Title: ptr("Why not? (optional) — dun tells the model")}},
			},
		},
	}}
}

// denyReason asks why, after the person said no to the allow question,
// when the editor takes forms; "" for no reason. The no has happened: the
// reason is optional, so decline, cancel, an empty answer or a failed
// request is a plain no, never the question left open.
func (s *session) denyReason(ctx context.Context, a *proto.Ask) string {
	s.mu.Lock()
	form := s.caps.form
	s.mu.Unlock()
	if !form {
		return ""
	}
	resp, err := s.peer.CreateElicitation(ctx, reasonRequest(s.id, a))
	if err != nil || ctx.Err() != nil || resp.Accept == nil {
		if err != nil && ctx.Err() == nil {
			s.log.Info("acp: elicitation/create failed; a no with no reason", "session", s.id, "err", err)
		}
		return ""
	}
	if v, ok := resp.Accept.Content[fieldReason]; ok && v.String != nil {
		return strings.TrimSpace(string(*v.String))
	}
	return ""
}

// elicit asks the question as a form. An editor that fails the request is
// asked as without elicitation: a permission request, or text.
func (s *session) elicit(ctx context.Context, stop context.CancelFunc, a *proto.Ask) {
	s.mu.Lock()
	scope := s.allowScope
	s.mu.Unlock()
	if !fileperm.IsFollowup(a.Options) || a.Multi {
		scope = ""
	}
	resp, err := s.peer.CreateElicitation(ctx, elicitRequest(s.id, a, scope))
	if err != nil && ctx.Err() == nil && !a.Multi && len(a.Options) > 0 {
		s.log.Info("acp: elicitation/create failed; asking with request_permission", "session", s.id, "err", err)
		s.permission(ctx, stop, a)
		return
	}
	defer stop()
	s.mu.Lock()
	if s.perm == a.AskID {
		s.perm, s.permStop = "", nil
	}
	s.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		// Answered elsewhere, or the turn ended: the SDK sent
		// $/cancel_request, and a late reply is not read.
		return
	case err != nil:
		s.log.Info("acp: elicitation/create failed; asking as text", "session", s.id, "err", err)
		s.askText(a)
		return
	}
	s.presence() // the person answered the form
	switch {
	case resp.Accept != nil:
		// What the editor sends, for the next report (DUN_ACP_TRACE=1).
		if s.trace != nil {
			s.trace.note(s.id, "elicitation accept content="+contentShape(a, resp.Accept.Content))
		}
		if v := elicitAnswer(a, resp.Accept.Content, scope); v != "" {
			_ = s.send("", &proto.Answer{Value: v, AskID: a.AskID})
			return
		}
		s.askText(a)
	case resp.Decline != nil:
		if no := rejectOption(a); no != "" {
			_ = s.send("", &proto.Answer{Value: no, AskID: a.AskID})
			return
		}
		s.askText(a)
	default: // cancel, or a future action
		s.askText(a)
	}
}
