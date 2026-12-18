package acp

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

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
//
// The file-access allow question (fileperm.IsAllow) is its own form
// (allowRequest): yes this session, yes this project, yes everywhere, or
// no, and the custom-answer field for typed words (Carl 2026-12-10,
// approved as a mockup: one screen picks the yes or no and its scope, the
// next how much). Its cancel is a no. The
// question after a yes (fileperm.IsFollowup) has no scope field: its
// cancel or decline opens the narrowest choice, what the person said yes
// to.
//
// accept sends the answer (other wins over the select; a select's value
// that is none of its options is typed words, taken as other when the
// question takes them; for multiple choice the checked ones and the words,
// joined ", " as the TUI joins them);
// decline is the Skip row for a question that takes a skip (proto.Ask.Skip,
// the model's): a skip answer, and the model decides itself; for any other
// question it sends the question's "no" option when it has one; cancel,
// decline with no "no", or an empty accept leaves the question open as text, the
// next prompt its answer (the TUI's esc parks a question the same way).

const (
	fieldAnswer = "answer"
	fieldOther  = "other"
)

// customAnswerMeta marks the free-text field as the custom answer: the keys
// JetBrains Air's own agent sends.
var customAnswerMeta = sdk.Meta{
	"_askUserQuestionCustomAnswer": json.RawMessage(`true`),
	"jetbrains":                    json.RawMessage(`{"air":{"customAnswer":true}}`),
}

func ptr[T any](v T) *T { return &v }

// formScope is the session and tool call a's form belongs to.
func formScope(session string, a *proto.Ask) *sdk.ElicitationSessionScope {
	scope := &sdk.ElicitationSessionScope{SessionId: sdk.SessionId(session)}
	if a.CallID != "" {
		scope.ToolCallId = ptr(sdk.ToolCallId(a.CallID))
	}
	return scope
}

// What a question's form carries beyond the schema (docs/acp.md "The
// choice list"; docs/dun-acp.md "The ask contract"): in _meta.dun for a
// client that reads it (dun-acp's desk), and in the words of the message
// and the fields' titles and descriptions for one that shows only the
// schema (IntelliJ):
//
//   - options: per option, in order, {value, detail?, recommended?}: the
//     rows of the desk's choice list, each one click, a detail its muted
//     line;
//   - recommended: the recommended option, apart from the default (a
//     default is only preselected); at most one for the model's questions
//     (harness checkAsk), a list for older readers; the field's title
//     names it too;
//   - multi: several may be picked, so the client keeps a Send button;
//   - freeText: a "Something else…" row for the person's own words (the
//     form's `other` field, sent with it);
//   - skip: a "Skip" row, last; it sends decline, and the model is told to
//     decide itself;
//   - deadline (RFC 3339), timeoutSeconds (left when the form was sent)
//     and onTimeout, for a dunctl ask --timeout: a countdown; the message
//     ends "Answer within 2m (by 15:04 UTC); …";
//   - agent: who asks. Only the root session's engine asks the person: a
//     sub-agent's dunctl ask goes to its parent (harness askctl.go), so it
//     is always "dun";
//   - index (and seq, its older name): the question's number since the
//     person's last prompt; from the second on the message starts
//     "Question 2: ". There is no total: the model asks one question per
//     call, the next after this one's answer;
//   - question: the question's own words, without those additions;
//   - brief and owner: the question's briefing (tl;dr, each option's pros,
//     cons and risks, the recommendation and why, links and files) and who
//     owns it, an ask step's owner (proto.Brief, proto.AskOwner;
//     docs/asks.md).
//
// The options stay a plain enum of the bare option strings: IntelliJ shows
// a plain enum (the titled oneOf/anyOf the spec also allows is not known
// to work there), and answers parse unchanged.

// askOnTimeout is what happens when a question's own timeout passes
// (harness askUser): the question closes and the model decides.
const askOnTimeout = "the question closes and dun decides without your answer"

// metaOption is one row of _meta.dun.options.
type metaOption struct {
	Value       string `json:"value"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// askMeta is _meta.dun of a's form, the seq'th question of the prompt.
func askMeta(a *proto.Ask, seq int, now time.Time) sdk.Meta {
	m := map[string]any{"agent": "dun", "question": a.Question}
	if seq > 0 {
		m["seq"], m["index"] = seq, seq
	}
	rec := recommendedOf(a)
	if len(rec) > 0 {
		m["recommended"] = rec
	}
	if len(a.Options) > 0 {
		opts := make([]metaOption, len(a.Options))
		for i, o := range a.Options {
			opts[i] = metaOption{Value: o, Detail: detailOf(a, i), Recommended: slices.Contains(rec, o)}
		}
		m["options"] = opts
		m["freeText"] = !a.NoCustom
	}
	if a.Multi {
		m["multi"] = true
	}
	if a.Skip {
		m["skip"] = true
	}
	if a.Brief != nil {
		m["brief"] = a.Brief // the briefing (docs/asks.md): the desk's queue shows it on top
	}
	if a.Owner != nil {
		m["owner"] = a.Owner
	}
	if dl, err := time.Parse(time.RFC3339, a.Deadline); err == nil {
		m["deadline"] = a.Deadline
		m["timeoutSeconds"] = max(0, int(dl.Sub(now).Round(time.Second)/time.Second))
		m["onTimeout"] = askOnTimeout
	}
	b, _ := json.Marshal(m)
	return sdk.Meta{"dun": json.RawMessage(b)}
}

// detailOf is option i's detail, or "".
func detailOf(a *proto.Ask, i int) string {
	if i < len(a.Details) {
		return strings.TrimSpace(a.Details[i])
	}
	return ""
}

// detailsText is the options' details as one description, for an editor
// that shows only the schema: "A: its tradeoff · B: …"; "" with none.
func detailsText(a *proto.Ask) string {
	var parts []string
	for i, o := range a.Options {
		if d := detailOf(a, i); d != "" {
			parts = append(parts, o+": "+d)
		}
	}
	return strings.Join(parts, " · ")
}

// recommendedOf is a's recommended options that are among its options.
func recommendedOf(a *proto.Ask) []string {
	rec := a.RecommendedAll
	if len(rec) == 0 && a.Recommended != "" {
		rec = []string{a.Recommended}
	}
	var out []string
	for _, r := range rec {
		if slices.Contains(a.Options, r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// askMessage is the form's message: the question, numbered from the
// second of a prompt, and the deadline with what follows it.
func askMessage(a *proto.Ask, seq int, now time.Time) string {
	msg := a.Question
	if seq > 1 {
		msg = "Question " + strconv.Itoa(seq) + ": " + msg
	}
	if dl, err := time.Parse(time.RFC3339, a.Deadline); err == nil {
		left := dl.Sub(now).Round(time.Second)
		if left < 0 {
			left = 0
		}
		msg += "\n\nAnswer within " + shortDuration(left) + " (by " + dl.UTC().Format("15:04 UTC") + "); after that " + askOnTimeout + "."
	}
	return msg
}

// shortDuration is d as "2m", "1m30s", "45s", "1h5m".
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// elicitRequest is the question as a form, on the tool call that asked:
// the seq'th question of the person's prompt.
func elicitRequest(session string, a *proto.Ask, seq int) sdk.CreateElicitationRequest {
	r := elicitForm(session, a)
	if r.Form != nil {
		now := time.Now()
		r.Form.Meta = askMeta(a, seq, now)
		r.Form.Message = askMessage(a, seq, now)
	}
	return r
}

func elicitForm(session string, a *proto.Ask) sdk.CreateElicitationRequest {
	if fileperm.IsAllow(a.Options) {
		return allowRequest(session, a)
	}
	scope := formScope(session, a)
	props := map[string]sdk.ElicitationPropertySchema{}
	var required []string
	custom := len(a.Options) > 0 && !a.NoCustom
	switch {
	case len(a.Options) == 0:
		props[fieldAnswer] = sdk.ElicitationPropertySchema{String: &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr("Answer")}}
		required = []string{fieldAnswer}
	case a.Multi:
		arr := &sdk.ElicitationPropertySchemaArray{Type: "array", Title: ptr(withRecommended("Choose one or more", a)),
			Items: sdk.MultiSelectItems{String: &sdk.MultiSelectItemsString{Type: "string", Enum: a.Options}}}
		if len(a.RecommendedAll) > 0 {
			arr.Default = a.RecommendedAll
		}
		props[fieldAnswer] = sdk.ElicitationPropertySchema{Array: arr}
	default:
		str := &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr(withRecommended("Choose one", a)), Enum: a.Options}
		if a.Recommended != "" && slices.Contains(a.Options, a.Recommended) {
			str.Default = ptr(a.Recommended)
		}
		props[fieldAnswer] = sdk.ElicitationPropertySchema{String: str}
	}
	if d := detailsText(a); d != "" {
		if f := props[fieldAnswer]; f.String != nil {
			f.String.Description = ptr(d)
		} else if f.Array != nil {
			f.Array.Description = ptr(d)
		}
	}
	if custom {
		props[fieldOther] = sdk.ElicitationPropertySchema{String: &sdk.ElicitationPropertySchemaString{
			Type: "string", Title: ptr("Other"), Description: ptr("Your own answer, in place of the choices"), Meta: customAnswerMeta}}
	} else if len(a.Options) > 0 {
		required = []string{fieldAnswer}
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

// withRecommended is a choice field's title naming the recommended
// option(s), for an editor that shows only the schema.
func withRecommended(title string, a *proto.Ask) string {
	if rec := recommendedOf(a); len(rec) > 0 {
		return title + " (recommended: " + strings.Join(rec, ", ") + ")"
	}
	return title
}

// elicitAnswer is the answer an accepted form gives; "" when it gives none
// the question takes.
func elicitAnswer(a *proto.Ask, content map[string]sdk.ElicitationContentValue) string {
	if fileperm.IsAllow(a.Options) {
		return allowAnswer(a, content)
	}
	return formAnswer(a, content)
}

// allowChoices is how the allow form shows each of the allow question's
// options, in their order: session, project, global, no.
var allowChoices = []string{"yes, this session", "yes, this project", "yes, everywhere (every project)", "no"}

// allowRequest is the file-access allow question as a form: the yes at a
// scope, or the no, this session its default, and other, the custom-answer
// field, for typed words ("no, that's my tax folder"). The choices are an
// enum of allowChoices' words (the plain enum IntelliJ shows for every
// other question), each read back as its option. A reason was a field of
// its own until Carl's test the same day: IntelliJ shows each plain field
// as a step of its own ("2/2 reason", after a yes too), and only the
// custom-answer field inline.
func allowRequest(session string, a *proto.Ask) sdk.CreateElicitationRequest {
	return sdk.CreateElicitationRequest{Form: &sdk.CreateElicitationForm{
		Mode:    "form",
		Message: a.Question,
		Session: formScope(session, a),
		RequestedSchema: sdk.ElicitationSchema{
			Type:  sdk.ElicitationSchemaTypeObject,
			Title: ptr("dun asks"),
			Properties: map[string]sdk.ElicitationPropertySchema{
				fieldAnswer: {String: &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr("Allow"),
					Enum: allowChoices, Default: ptr(allowChoices[0])}},
				fieldOther: {String: &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr("Other"),
					Description: ptr("Start with yes or no; the words after it go to the model"), Meta: customAnswerMeta}},
			},
		},
	}}
}

// allowAnswer is the allow form's answer: typed words (other, or words in
// the select that are no choice) as typed, for fileperm.ParseAllow to read
// or ask again; else the option picked.
func allowAnswer(a *proto.Ask, content map[string]sdk.ElicitationContentValue) string {
	if v := contentStr(content, fieldOther); v != "" {
		return v
	}
	v := contentStr(content, fieldAnswer)
	if i := slices.IndexFunc(allowChoices, func(c string) bool { return strings.EqualFold(c, v) }); i >= 0 && i < len(a.Options) {
		return a.Options[i]
	}
	if i := slices.IndexFunc(a.Options, func(o string) bool { return strings.EqualFold(o, v) }); i >= 0 {
		return a.Options[i]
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
		case slices.Contains(a.Options, s), k == fieldAnswer && slices.Contains(allowChoices, s):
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

// elicit asks the question as a form. An editor that fails the request is
// asked as without elicitation: a permission request, or text.
func (s *session) elicit(ctx context.Context, stop context.CancelFunc, a *proto.Ask, seq int) {
	resp, err := s.peer.CreateElicitation(ctx, elicitRequest(s.id, a, seq))
	if err != nil && ctx.Err() == nil && !a.Multi && len(a.Options) > 0 {
		s.log.Info("acp: elicitation/create failed; asking with request_permission", "session", s.id, "err", err)
		s.permission(ctx, stop, a)
		return
	}
	defer stop()
	s.mu.Lock()
	if s.perm == a.AskID && s.permOf == a {
		s.perm, s.permOf, s.permStop = "", nil, nil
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
		if v := elicitAnswer(a, resp.Accept.Content); v != "" {
			_ = s.send("", &proto.Answer{Value: v, AskID: a.AskID})
			return
		}
		s.askText(a)
	case fileperm.IsAllow(a.Options) && resp.Decline == nil:
		// Cancel on the allow form is a no, as closing a permission
		// dialog is: the turn goes on without the file.
		_ = s.send("", &proto.Answer{Value: fileperm.Deny, AskID: a.AskID})
	case fileperm.IsFollowup(a.Options):
		// No answer to how much opens what the person said yes to: the
		// narrowest choice, as the harness does for a cancelled ask.
		_ = s.send("", &proto.Answer{Value: a.Options[0], AskID: a.AskID})
	case resp.Decline != nil && a.Skip:
		// The Skip row: the model is told to decide itself.
		_ = s.send("", &proto.Answer{AskID: a.AskID, Skip: true})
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
