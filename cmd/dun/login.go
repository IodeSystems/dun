package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"
)

// /login, /logout and /provider for a client with no TUI (an ACP editor,
// the web app), Carl 2026-12-09. They store an AI service's address and
// key, through the TUI's writer (dunconfig.ApplyProviderOp).
//
// The key never travels as a message's text: a /login line with more than
// a name is refused (routeSlash), and the event that answers it does not
// repeat it (slashShown). /login [name] asks with a form question
// (proto.Ask.Fields): the key field is secret, the answered event carries
// proto.AnsweredSecret, not the answer, and the key goes from the answer
// to the check (the service's model list) and to config.json, and nowhere
// else. A client that shows no forms sees only "cancel".

// engineAsk is the engine's Config.Ask: the question as an ask event, the
// answer read from in.answers. askMu: one question open at a time. Every
// question (the model's ask_user, a mount, /login's form) reads the next
// line of in.answers; two open at once could each take the other's answer.
func engineAsk(em *emitter, in *inputStream) func(actx context.Context, q string, opts []string, multi, noCustom bool, rec []string) (string, error) {
	// A channel, not a mutex: a question waiting its turn behind an open
	// one gives up with its ctx (a spawn's start past its deadline), where
	// a mutex held it for as long as the open one stayed open.
	askMu := make(chan struct{}, 1)
	return func(actx context.Context, q string, opts []string, multi bool, noCustom bool, rec []string) (string, error) {
		// A model approval (harness modelgate.go) may stay open past its
		// turn, for hours: it takes no slot, and its answers come by its
		// ask id (in.route), so ask_user, a mount and /login still ask
		// beside it.
		move := modelperm.IsApproval(opts) && askFieldsFrom(actx) == nil
		if !move {
			// Free: it is this one's, whatever its ctx (an ended call's
			// question is still asked and closed, for every client to see).
			select {
			case askMu <- struct{}{}:
			default:
				select {
				case askMu <- struct{}{}:
				case <-actx.Done():
					return "", actx.Err()
				}
			}
			defer func() { <-askMu }()
		}
		// Paused for the whole wait: the person deciding is not the turn
		// working, and a question left open should never be what kills the
		// turn that asked it.
		return withoutClock(func() (string, error) {
			callID := em.turn.callID()
			if tc := harness.CallFrom(actx); tc != nil {
				callID = tc.ID // a replayed call has no tool_call event of this engine's
			}
			// A form (/login's) is a command's, not the turn's call's.
			fields := askFieldsFrom(actx)
			if fields != nil {
				callID = ""
			}
			ask := newAskEvent(callID, q, opts, multi, noCustom, rec)
			ask.Fields = fields
			if x := harness.AskExtraFrom(actx); fields == nil {
				ask.Details, ask.Skip, ask.Brief, ask.Owner = x.Details, x.Skip, x.Brief, x.Owner
			}
			if dl, ok := harness.AskDeadlineFrom(actx); ok {
				ask.Deadline = dl.UTC().Format(time.RFC3339) // dunctl ask --timeout
			}
			if id := harness.AskIDFrom(actx); id != "" {
				ask.AskID = id // asked again after a restart: the same question
			}
			// The person's question (ask_user's, dunctl ask's): a message
			// they send while it is open answers it (replyAsk). Not a form
			// (a key is never typed into the chat) nor dun's own questions.
			if x := harness.AskExtraFrom(actx); fields == nil && x.Skip && !ask.HasSecret() {
				defer in.asking(ask.AskID)()
			}
			defer in.opened(ask.AskID, callID)() // before the ask goes out: an answer may follow at once
			answers := (<-chan proto.Answer)(in.answers)
			if move {
				ch, done := in.route(ask.AskID)
				defer done()
				answers = ch
			}
			em.emit(ask)
			// A stop while it is open suspends it: the next engine asks it
			// again (harness replay.go). pull: the turn keeps its slot.
			a, err := awaitAnswerOrStop(actx, answers, in.quit, ask.AskID)
			if err != nil && move {
				// A model approval is never asked again by the next engine:
				// whatever ended it, every client closes it (the harness
				// tells the model, modelgate.go).
				why := err.Error()
				if reason, ok := harness.EndedReason(actx); ok {
					why = harness.EndedText(reason)
				}
				em.emit(&proto.Answered{Value: "closed without an answer: " + why, AskID: ask.AskID, By: "ended"})
				return "", err
			}
			if err != nil {
				if reason, ok := harness.EndedReason(actx); ok {
					// End call (harness toolend.go): the question is
					// withdrawn from every client, and the turn goes on.
					em.emit(&proto.Answered{Value: harness.EndedText(reason), AskID: ask.AskID, By: "ended"})
					return "", err
				}
				if errors.Is(actx.Err(), context.DeadlineExceeded) {
					// Its own timeout (dunctl ask --timeout): every client
					// closes the question, as for an answer.
					em.emit(&proto.Answered{Value: askTimedOut, AskID: ask.AskID, By: "timeout"})
				}
				return "", err
			}
			if a.Skip && ask.Skip {
				em.emit(&proto.Answered{Value: askSkipped, AskID: ask.AskID, By: a.By})
				return "", harness.ErrAskSkipped
			}
			// A form with a key: its answer is the engine's alone, never in
			// an event every client (and dund's ring) gets.
			said := a.Value
			if ask.HasSecret() {
				said = proto.AnsweredSecret
			}
			if a.By == answerByChat {
				// A reply in the chat: the person's message as they sent it
				// (every client shows it), then the question closed; the
				// model reads it as the question's answer.
				em.emit(&proto.UserEcho{ID: harness.NewMessageID(), Content: a.Value})
				em.emit(&proto.Answered{Value: a.Value, AskID: ask.AskID, By: a.By})
				return harness.AskReplied + a.Value, nil
			}
			em.emit(&proto.Answered{Value: said, AskID: ask.AskID, By: a.By})
			return a.Value, nil
		})
	}
}

// askFieldsKey carries a form's fields to the engine's ask (engineAsk).
type askFieldsKey struct{}

func withAskFields(ctx context.Context, f []proto.AskField) context.Context {
	return context.WithValue(ctx, askFieldsKey{}, f)
}

// askFieldsFrom is the form a question asked under ctx is, or nil.
func askFieldsFrom(ctx context.Context) []proto.AskField {
	f, _ := ctx.Value(askFieldsKey{}).([]proto.AskField)
	return f
}

// The login form's fields, by name.
const (
	loginName = "name"
	loginURL  = "url"
	loginKey  = "key"
)

// loginCancel is the login question's one option: a client that shows no
// forms can only cancel it.
const loginCancel = "cancel"

// loginTyped answers a /login line that carries more than a name: the key
// is never taken from a message.
const loginTyped = "login: the address and key go in a form, never in a message — /login [name] opens it (in a terminal: dun login). Nothing was saved."

// loginCheckTimeout bounds the login's check of the service.
var loginCheckTimeout = 6 * time.Second

// loginForm is the form for /login name: the name, the address (a saved
// provider's, when name is one), and the key, secret.
func loginForm(name string) (string, []proto.AskField) {
	q := "Log in to an AI service (an OpenAI-compatible endpoint): its name, address and key. The key is saved privately to " + dunconfig.ConfigPath() + " and never shown."
	keyNote := "Leave empty for a local server that needs none."
	addr := ""
	if p, ok := dunconfig.LoadConfig().Named(name); ok {
		q = "Log in to " + name + " again: its address and key. The key is saved privately to " + dunconfig.ConfigPath() + " and never shown."
		addr = p.URL
		if p.Key != "" {
			keyNote = "Leave empty to keep the saved key."
		}
	}
	return q, []proto.AskField{
		{Name: loginName, Title: "Name", Description: "One word you call it by: /model <name> <model>.", Default: name, Required: true},
		{Name: loginURL, Title: "Address", Description: "The service's base URL, as https://api.openai.com or http://localhost:11434.", Default: addr, Required: true},
		{Name: loginKey, Title: "API key", Description: keyNote, Secret: true},
	}
}

// loginControl is the engine's "login" control: action is the name typed,
// or "". It asks the form, checks the service with the key given, and
// saves. Detached: it asks.
func loginControl(ctx context.Context, h *harness.Harness, action string) string {
	name := strings.TrimSpace(action)
	q, fields := loginForm(name)
	ans, err := h.AskUser(withAskFields(ctx, fields), q, []string{loginCancel}, true, "")
	if err != nil {
		return "login: " + err.Error() + " — nothing saved"
	}
	if strings.TrimSpace(ans) == "" || strings.EqualFold(strings.TrimSpace(ans), loginCancel) {
		return "login: cancelled — nothing saved"
	}
	var vals map[string]string
	if json.Unmarshal([]byte(ans), &vals) != nil {
		// Never the answer itself: it may be a key typed as text.
		return "login: the answer was not the form's — /login needs a client that shows forms (in a terminal: dun login). Nothing was saved."
	}
	return loginSave(vals[loginName], vals[loginURL], vals[loginKey], func(u, key string) ([]string, dunconfig.ModelsFail) {
		return dunconfig.AskModels(&http.Client{Timeout: loginCheckTimeout}, u, key)
	})
}

// loginSave checks the service at u with key (a saved provider's key when
// none is given) and saves the login, as the TUI's form does
// (saveProvider, loginChecked): a refused key or nothing answering saves
// nothing. The key is in no answer.
func loginSave(name, u, key string, check func(u, key string) ([]string, dunconfig.ModelsFail)) string {
	name, u, key = strings.TrimSpace(name), strings.TrimRight(strings.TrimSpace(u), "/"), strings.TrimSpace(key)
	if name == "" || strings.ContainsAny(name, " \t") {
		return "login: a provider name is one word — nothing saved"
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "login: the address starts with http:// or https:// — nothing saved"
	}
	use := key
	if p, ok := dunconfig.LoadConfig().Named(name); ok && use == "" {
		use = p.Key // again under a saved name: an empty key keeps it
	}
	ids, f := check(u, use)
	scrub := func(s string) string {
		if use != "" {
			s = strings.ReplaceAll(s, use, "…")
		}
		return s
	}
	switch {
	case f.Refused:
		return "login: " + name + ": the key was refused — " + scrub(f.Why) + " · nothing saved"
	case f.Unreachable:
		return "login: " + name + ": could not reach " + u + " — " + scrub(f.Why) + " · nothing saved"
	}
	providersMu.Lock()
	msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "login", Name: name, URL: u, Key: key})
	providersMu.Unlock()
	if err != nil {
		return "login: " + scrub(err.Error())
	}
	switch {
	case len(ids) > 0:
		msg += " · " + modelCount(len(ids)) + " · /model " + name + " <model> picks one"
	default:
		msg += " · it lists no models: /model use " + name + "/<model-id>"
	}
	return msg
}

func modelCount(n int) string {
	if n == 1 {
		return "1 model"
	}
	return fmt.Sprintf("%d models", n)
}

// providerRow is one provider in /provider's answer.
type providerRow struct {
	name, url string
	key       bool
	ids       []string
	err       string
}

// providersControl is the engine's "providers" control: "" lists the
// providers; "logout <name>" forgets one; "rename <old> <new>" renames one.
func providersControl(action string) string {
	f := strings.Fields(action)
	switch {
	case len(f) == 0:
		cfg := dunconfig.LoadConfig()
		ps := cfg.ProviderList()
		rows := make([]providerRow, len(ps))
		var wg sync.WaitGroup
		for i, p := range ps {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ids, why := dunconfig.ListModels(p.URL, p.Key)
				if p.Key != "" { // a service's error that repeats the key
					why = strings.ReplaceAll(why, p.Key, "…")
				}
				rows[i] = providerRow{name: p.Name, url: p.URL, key: p.Key != "", ids: ids, err: why}
			}()
		}
		wg.Wait()
		return providersText(rows, engineURL, engineModel)
	case len(f) == 2 && f[0] == "logout":
		providersMu.Lock()
		defer providersMu.Unlock()
		msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "logout", Name: f[1]})
		if err != nil {
			return "logout: " + err.Error()
		}
		return msg + " · its address and key are forgotten"
	case len(f) == 3 && f[0] == "rename":
		providersMu.Lock()
		defer providersMu.Unlock()
		msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "rename", Name: f[1], NewName: f[2]})
		if err != nil {
			return "login: " + err.Error()
		}
		return msg
	}
	return providerUsage
}

// providerUsage is /provider's usage line.
const providerUsage = "usage: /provider [list | login [name] | logout <name>]"

// providerIDsShown is how many of a provider's model ids /provider names.
const providerIDsShown = 8

// providersText renders /provider: each provider, the one in use (inURL,
// with inModel), its address, whether it has a key (never the key) and its
// models, or why it lists none.
func providersText(rows []providerRow, inURL, inModel string) string {
	if len(rows) == 0 {
		return "no provider — /login to connect one (a form; in a terminal: dun login)"
	}
	var b strings.Builder
	b.WriteString("providers")
	for _, r := range rows {
		mark, line := "  ", r.name
		if inURL != "" && strings.TrimRight(r.url, "/") == strings.TrimRight(inURL, "/") {
			mark = "● "
			if inModel != "" {
				line += " — in use: " + inModel
			}
		}
		models := "✗ lists no models"
		switch {
		case len(r.ids) > 0:
			models = modelCount(len(r.ids)) + ": " + strings.Join(r.ids[:min(len(r.ids), providerIDsShown)], ", ")
			if len(r.ids) > providerIDsShown {
				models += ", …"
			}
		case r.err != "":
			models = "✗ " + r.err
		}
		key := "no key"
		if r.key {
			key = "key set"
		}
		fmt.Fprintf(&b, "\n%s%s\n    %s · %s · %s", mark, line, r.url, key, models)
	}
	b.WriteString("\n/model picks a model from any of them · /login [name] adds or edits one (a form) · /logout <name> forgets one")
	return b.String()
}

// loginLine reports a slash line that is /login (or /provider login) with
// more than a name after it: it may hold a key.
func loginLine(line string) bool {
	f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "/"))
	if len(f) > 0 && strings.EqualFold(f[0], "provider") {
		f = f[1:]
	}
	return len(f) > 2 && strings.EqualFold(f[0], "login") && !(len(f) == 4 && strings.EqualFold(f[1], "rename"))
}

// slashShown is a slash line as the event answering it repeats it, and the
// session keeps it: a /login line that may hold a key is its command alone.
func slashShown(line string) string {
	if loginLine(line) {
		return "login"
	}
	return line
}
