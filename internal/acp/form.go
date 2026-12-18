package acp

import (
	"context"
	"encoding/json"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// dun's form questions (proto.Ask.Fields), the one /login asks for an AI
// service's name, address and key (cmd/dun/login.go; docs/acp.md
// "Prompts"; Carl 2026-12-09). An editor that takes forms gets one field
// per field, the key's marked secret in _meta (ACP's string schema has no
// password format); its answer is a JSON object of the values, sent to the
// engine and nowhere else: never shown as text, and the trace has the
// keys and kinds only (contentShape). Anything but an accept, or an editor
// that takes no forms, is the question's way out (its one option,
// "cancel"): a form is never asked as text, so a key is never typed into
// the chat.

// loginTerminal is what an editor that takes no forms is told for /login.
const loginTerminal = "/login asks for the address and key in a form, and this editor shows no forms (elicitation). Run `dun login` in a terminal, or /login in dun's TUI; the key never goes in a message."

// secretMeta marks a secret field, for an editor that masks one.
var secretMeta = sdk.Meta{"secret": json.RawMessage(`true`), "dun": json.RawMessage(`{"secret":true}`)}

// formRequest is a form question as elicitation/create.
func formRequest(session string, a *proto.Ask) sdk.CreateElicitationRequest {
	props := map[string]sdk.ElicitationPropertySchema{}
	var required []string
	for _, f := range a.Fields {
		str := &sdk.ElicitationPropertySchemaString{Type: "string", Title: ptr(f.Title)}
		if f.Description != "" {
			str.Description = ptr(f.Description)
		}
		if f.Default != "" && !f.Secret {
			str.Default = ptr(f.Default)
		}
		if f.Secret {
			str.Meta = secretMeta
		}
		props[f.Name] = sdk.ElicitationPropertySchema{String: str}
		if f.Required {
			required = append(required, f.Name)
		}
	}
	return sdk.CreateElicitationRequest{Form: &sdk.CreateElicitationForm{
		Mode:    "form",
		Message: a.Question,
		Session: &sdk.ElicitationSessionScope{SessionId: sdk.SessionId(session)},
		RequestedSchema: sdk.ElicitationSchema{
			Type:       sdk.ElicitationSchemaTypeObject,
			Title:      ptr("dun asks"),
			Properties: props,
			Required:   required,
		},
	}}
}

// formValues is an accepted form's answer: each field's value by name,
// as JSON.
func formValues(a *proto.Ask, content map[string]sdk.ElicitationContentValue) string {
	vals := map[string]string{}
	for _, f := range a.Fields {
		vals[f.Name] = contentStr(content, f.Name)
	}
	b, _ := json.Marshal(vals)
	return string(b)
}

// formWayOut is the answer that leaves a form question: its one option.
func formWayOut(a *proto.Ask) string {
	if len(a.Options) > 0 {
		return a.Options[0]
	}
	return ""
}

// askForm asks a form question. Without forms, or when the editor fails
// or the person declines, the question's way out is sent.
func (s *session) askForm(a *proto.Ask, form bool) {
	if !form {
		s.text("\n\n" + loginTerminal + "\n")
		_ = s.send("", &proto.Answer{Value: formWayOut(a), AskID: a.AskID})
		return
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.perm, s.permOf, s.permStop = a.AskID, a, stop
	s.mu.Unlock()
	go func() {
		defer stop()
		resp, err := s.peer.CreateElicitation(ctx, formRequest(s.id, a))
		s.mu.Lock()
		if s.perm == a.AskID && s.permOf == a {
			s.perm, s.permOf, s.permStop = "", nil, nil
		}
		s.mu.Unlock()
		if ctx.Err() != nil {
			return // answered elsewhere
		}
		v := formWayOut(a)
		switch {
		case err != nil:
			s.log.Info("acp: elicitation/create failed; the form question is left", "session", s.id, "err", err)
			s.text("\n\n" + strings.Replace(loginTerminal, "this editor shows no forms (elicitation)", "this editor could not show the form", 1) + "\n")
		case resp.Accept != nil:
			s.presence()
			if s.trace != nil {
				s.trace.note(s.id, "elicitation accept content="+contentShape(a, resp.Accept.Content))
			}
			v = formValues(a, resp.Accept.Content)
		default:
			s.presence()
		}
		_ = s.send("", &proto.Answer{Value: v, AskID: a.AskID})
	}()
}

// loginTyped answers a /login with more than a name: it may hold a key,
// and is not sent on.
const loginTyped = "The address and key go in a form, never in a message: /login [name] opens it. Nothing was sent to dun; the line you typed is still in this chat — if it held a key, consider that key exposed."

// loginPrompt is the bridge's own answer to a /login (or /provider login)
// it does not send on: one with more than a name, or any from an editor
// that takes no forms. "" sends it on.
func (s *session) loginPrompt(text string) string {
	line, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	if !ok {
		return ""
	}
	f := strings.Fields(line)
	if len(f) > 1 && strings.EqualFold(f[0], "provider") {
		f = f[1:]
	}
	if len(f) == 0 || !strings.EqualFold(f[0], "login") {
		return ""
	}
	f = f[1:]
	switch {
	case len(f) == 3 && strings.EqualFold(f[0], "rename"):
		return ""
	case len(f) > 1:
		return loginTyped
	}
	s.mu.Lock()
	form := s.caps.form
	s.mu.Unlock()
	if !form {
		return loginTerminal
	}
	return ""
}
