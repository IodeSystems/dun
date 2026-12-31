package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// /skill, /login, /logout and /provider are the engine's, so an ACP editor
// is offered them (Carl 2026-12-09).
func TestCommandList_LoginSkill(t *testing.T) {
	want := map[string]string{"skill": "drop,on,off,unset,mode,drafts,show,approve,reject", "login": "", "logout": "", "provider": "list,login,logout"}
	for _, c := range enginecmd.CommandList(nil, "").Items {
		w, ok := want[c.Name]
		if !ok {
			continue
		}
		var vals []string
		for _, ch := range c.Choices {
			vals = append(vals, ch.Value)
		}
		if strings.Join(vals, ",") != w || c.Description == "" || c.Group == "" {
			t.Errorf("/%s: choices %v, group %q", c.Name, vals, c.Group)
		}
		delete(want, c.Name)
	}
	for n := range want {
		t.Errorf("/%s is not in the engine's command list", n)
	}
}

// The engine routes them; a /login line with more than a name is answered
// with why, never sent on.
func TestRouteSlash_LoginSkill(t *testing.T) {
	type call struct{ kind, a, b string }
	var calls []call
	r := slashRoutes{
		server:  func(a, b string) { calls = append(calls, call{"server", a, b}) },
		control: func(a, b string) { calls = append(calls, call{"control", a, b}) },
		reset:   func(clearChoice) { calls = append(calls, call{"reset", "", ""}) },
		reply:   func(m string) { calls = append(calls, call{"reply", m, ""}) },
	}
	for line, want := range map[string]call{
		"/skill":                            {"control", "skill", ""},
		"/skill info":                       {"control", "skill", "info"},
		"/skill Deploy to Staging":          {"control", "skill", "Deploy to Staging"},
		"/skill off Deploy --Project":       {"control", "skill", "off Deploy --Project"},
		"/skill mode surfaced":              {"control", "skill", "mode surfaced"},
		"/skill drafts":                     {"control", "skilldrafts", "drafts"},
		"/login":                            {"control", "login", ""},
		"/login gw":                         {"control", "login", "gw"},
		"/login gw https://gw sk-SECRET":    {"reply", loginTyped, ""},
		"/login rename gw gate":             {"control", "providers", "rename gw gate"},
		"/logout gw":                        {"control", "providers", "logout gw"},
		"/logout":                           {"reply", "usage: /logout <provider>", ""},
		"/provider":                         {"control", "providers", ""},
		"/provider list":                    {"control", "providers", ""},
		"/provider login":                   {"control", "login", ""},
		"/provider login gw":                {"control", "login", "gw"},
		"/provider login gw http://x sk-xx": {"reply", loginTyped, ""},
		"/provider logout gw":               {"control", "providers", "logout gw"},
		"/provider frob":                    {"reply", providerUsage, ""},
	} {
		calls = nil
		routeSlash(line, r)
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("%q: %v, want %v", line, calls, want)
		}
	}
	for line, want := range map[string]string{
		"login gw https://gw sk-SECRET":    "login",
		"/provider login gw http://x sk-x": "login",
		"login gw":                         "login gw",
		"login rename a b":                 "login rename a b",
		"skill deploy now":                 "skill deploy now",
	} {
		if got := slashShown(line); got != want {
			t.Errorf("slashShown(%q) = %q, want %q", line, got, want)
		}
	}
}

// /provider's text: each provider, the one in use, its address, whether a
// key is set (never the key) and its models.
func TestProvidersText(t *testing.T) {
	got := providersText([]providerRow{
		{name: "gw", url: "http://gw:4000", key: true, ids: []string{"qwen3-big", "qwen3-small"}},
		{name: "local", url: "http://localhost:11434", err: "dial tcp: connection refused"},
	}, "http://gw:4000/", "qwen3-big")
	t.Log("\n" + got)
	for _, want := range []string{
		"● gw — in use: qwen3-big",
		"http://gw:4000 · key set · 2 models: qwen3-big, qwen3-small",
		"  local\n    http://localhost:11434 · no key · ✗ dial tcp: connection refused",
		"/login [name] adds or edits one (a form)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	if got := providersText(nil, "", ""); !strings.Contains(got, "no provider — /login") {
		t.Errorf("none: %q", got)
	}
}

// modelsServer answers a model list for key, and a 401 that repeats the
// key it was sent otherwise (as some services do).
func modelsServer(t *testing.T, key string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got != key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"bad key `+got+`"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-big"},{"id":"qwen3-small"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// loginSave checks the service with the key before it saves; a refused key
// saves nothing, and no answer repeats the key, even when the service's
// error does. A login again with no key keeps the saved one; logout forgets.
func TestLoginSaveAndLogout(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	const key = "sk-GOOD-0123456789"
	srv := modelsServer(t, key)
	check := func(u, k string) ([]string, dunconfig.ModelsFail) {
		return dunconfig.AskModels(&http.Client{Timeout: 2 * time.Second}, u, k)
	}

	msg := loginSave("gw", srv.URL, "sk-WRONG-999", check)
	if !strings.Contains(msg, "the key was refused") || !strings.Contains(msg, "nothing saved") || strings.Contains(msg, "sk-WRONG-999") {
		t.Errorf("refused: %q", msg)
	}
	if _, ok := dunconfig.LoadConfig().Named("gw"); ok {
		t.Fatal("a refused key was saved")
	}
	if msg := loginSave("two words", srv.URL, key, check); !strings.Contains(msg, "one word") {
		t.Errorf("a bad name: %q", msg)
	}
	if msg := loginSave("gw", "gw:4000", key, check); !strings.Contains(msg, "http:// or https://") {
		t.Errorf("a bad address: %q", msg)
	}

	msg = loginSave("gw", srv.URL+"/", key, check)
	if !strings.Contains(msg, "logged in to gw") || !strings.Contains(msg, "key set") || !strings.Contains(msg, "2 models") || strings.Contains(msg, key) {
		t.Errorf("saved: %q", msg)
	}
	if p, ok := dunconfig.LoadConfig().Named("gw"); !ok || p.Key != key || p.URL != srv.URL {
		t.Fatalf("saved %+v", p)
	}
	// Again with no key: the saved one is checked and kept.
	if msg := loginSave("gw", srv.URL, "", check); !strings.Contains(msg, "logged in to gw") {
		t.Errorf("again: %q", msg)
	}
	if p, _ := dunconfig.LoadConfig().Named("gw"); p.Key != key {
		t.Errorf("the key was not kept: %+v", p)
	}

	list := providersControl("")
	if !strings.Contains(list, "gw") || !strings.Contains(list, "key set") || strings.Contains(list, key) {
		t.Errorf("/provider: %q", list)
	}
	if msg := providersControl("logout gw"); !strings.Contains(msg, "logged out of gw") {
		t.Errorf("logout: %q", msg)
	}
	if _, ok := dunconfig.LoadConfig().Named("gw"); ok {
		t.Error("logout kept it")
	}
	if msg := providersControl("logout gw"); !strings.Contains(msg, "not logged in to gw") {
		t.Errorf("logout again: %q", msg)
	}
}

// /skill's engine side: the list with each skill's switch; off and on; a
// skill used is the message SkillUse writes; one that is off says so; part
// of a name finds it.
func TestSkillControl(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	for name, desc := range map[string]string{"deploy": "ship it", "review": "review a diff"} {
		sk := filepath.Join(home, ".dun", "skills", name)
		if err := os.MkdirAll(sk, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sk, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: "+desc+"\n---\nbody"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws := t.TempDir()
	h, err := harness.Start(context.Background(), harness.Config{Workspace: ws, NonInteractive: true,
		SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Exec: &harness.HostShell{Dir: ws}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	msg, use, changed := skillControl(h, "")
	t.Log("\n" + msg)
	if use != "" || changed || !strings.Contains(msg, "skills · 2 of 2 on · mode") ||
		!strings.Contains(msg, "on  deploy · user — ship it") || !strings.Contains(msg, "/skill <name> [text] uses one") {
		t.Errorf("/skill: %q", msg)
	}
	if msg, _, changed = skillControl(h, "off deploy"); !changed || !strings.Contains(msg, "deploy") {
		t.Errorf("/skill off deploy: %q", msg)
	}
	if msg, _, _ = skillControl(h, "list"); !strings.Contains(msg, "1 of 2 on") || !strings.Contains(msg, "off deploy (session)") {
		t.Errorf("after off: %q", msg)
	}
	if msg, use, _ = skillControl(h, "deploy to staging"); use != "" || !strings.Contains(msg, "deploy is off in this session — /skill on deploy") {
		t.Errorf("an off skill used: %q %q", msg, use)
	}
	if _, use, _ = skillControl(h, "review the PR Now"); use != harness.SkillUse("review", "the PR Now") {
		t.Errorf("used: %q", use)
	}
	if _, use, _ = skillControl(h, "rev"); use != harness.SkillUse("review", "") {
		t.Errorf("part of a name: %q", use)
	}
	if msg, _, _ = skillControl(h, "nothing"); !strings.Contains(msg, "no skill matches nothing") {
		t.Errorf("none: %q", msg)
	}
	if msg, _, _ = skillControl(h, "on"); msg != skillUsage {
		t.Errorf("on alone: %q", msg)
	}
}

// loginRig runs the engine over pipes with its own ask (engineAsk), as
// main.go wires it: every event's line is kept.
type loginRig struct {
	t      *testing.T
	inW    io.Writer
	mu     sync.Mutex
	lines  []string
	events chan map[string]any
	home   string
}

func newLoginRig(t *testing.T) *loginRig {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	h, err := harness.Start(ctx, harness.Config{Workspace: home, Servers: []mcpserver.Server{},
		SessionFile: filepath.Join(home, "s.jsonl"), Ask: engineAsk(em, in), Exec: &harness.HostShell{Dir: home}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	em.turn.h = func() *harness.Harness { return h }
	go runProgrammatic(ctx, h, em, in, nil, firstTurn{}, closeCtx{})
	g := &loginRig{t: t, inW: inW, events: make(chan map[string]any, 512), home: home}
	go func() {
		sc := bufio.NewScanner(evR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			g.mu.Lock()
			g.lines = append(g.lines, sc.Text())
			g.mu.Unlock()
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				g.events <- ev
			}
		}
	}()
	return g
}

func (g *loginRig) send(payload any) {
	g.t.Helper()
	b, _ := json.Marshal(proto.NewCommand("", payload))
	if _, err := g.inW.Write(append(b, '\n')); err != nil {
		g.t.Fatal(err)
	}
}

func (g *loginRig) waitFor(what string, match func(map[string]any) bool) map[string]any {
	g.t.Helper()
	deadline := testwait.After(g.t)
	for {
		select {
		case ev := <-g.events:
			if match(ev) {
				return ev
			}
		case <-deadline:
			g.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// /login from a client with no TUI: the engine asks a form whose key field
// is secret, checks the service with the key, and saves it. The key is in
// config.json and nowhere else: not in any event (the answered one says
// it was answered in a form), not in the session file, which keeps the
// command and its answer. A /login typed with a key is refused, and that
// line is not kept either.
func TestEngineLoginForm_KeyStaysOut(t *testing.T) {
	g := newLoginRig(t)
	g.waitFor("ready", func(ev map[string]any) bool { return ev["type"] == "ready" })
	const key = "sk-FORM-SECRET-4242"
	srv := modelsServer(t, key)

	g.send(&proto.ControlCmd{ID: "slash", Action: "login"})
	ask := g.waitFor("the form", func(ev map[string]any) bool { return ev["type"] == "ask" })
	fields, _ := ask["fields"].([]any)
	if len(fields) != 3 {
		t.Fatalf("the form: %v", ask)
	}
	if f := fields[2].(map[string]any); f["name"] != loginKey || f["secret"] != true {
		t.Errorf("the key field: %v", f)
	}
	if opts, _ := ask["options"].([]any); len(opts) != 1 || opts[0] != loginCancel || ask["no_custom"] != true {
		t.Errorf("a client without forms can only cancel: %v", ask)
	}
	ans, _ := json.Marshal(map[string]string{loginName: "gw", loginURL: srv.URL, loginKey: key})
	g.send(&proto.Answer{AskID: ask["ask_id"].(string), Value: string(ans)})
	answered := g.waitFor("answered", func(ev map[string]any) bool { return ev["type"] == "answered" })
	if answered["value"] != proto.AnsweredSecret {
		t.Errorf("answered: %v", answered)
	}
	reply := g.waitFor("the login's reply", func(ev map[string]any) bool { return ev["type"] == "control" && ev["id"] == "login" })
	if msg, _ := reply["message"].(string); !strings.Contains(msg, "logged in to gw") || !strings.Contains(msg, "key set") {
		t.Errorf("reply: %v", reply)
	}
	if p, ok := dunconfig.LoadConfig().Named("gw"); !ok || p.Key != key {
		t.Fatalf("not saved: %+v", p)
	}
	g.waitFor("the models", func(ev map[string]any) bool { return ev["type"] == "models" })

	// Typed with a key: refused, and the line is not repeated.
	g.send(&proto.ControlCmd{ID: "slash", Action: "login gw " + srv.URL + " sk-TYPED-777"})
	typed := g.waitFor("the refusal", func(ev map[string]any) bool { return ev["type"] == "control" && ev["id"] == "slash" })
	if typed["action"] != "login" || typed["message"] != loginTyped {
		t.Errorf("typed: %v", typed)
	}
	// Cancelled: nothing saved.
	g.send(&proto.ControlCmd{ID: "slash", Action: "provider login other"})
	ask = g.waitFor("the form again", func(ev map[string]any) bool { return ev["type"] == "ask" })
	g.send(&proto.Answer{AskID: ask["ask_id"].(string), Value: loginCancel})
	if r := g.waitFor("cancelled", func(ev map[string]any) bool { return ev["type"] == "control" && ev["id"] == "login" }); !strings.Contains(r["message"].(string), "cancelled") {
		t.Errorf("cancel: %v", r)
	}

	// The session's appends land after the replies: wait for them, not a
	// fixed time (a loaded box took longer than 200ms).
	var sess []byte
	testwait.Eventually(t, func() bool { // at the limit, the checks below say what is missing
		var err error
		sess, err = os.ReadFile(filepath.Join(g.home, "s.jsonl"))
		return err == nil && strings.Contains(string(sess), "logged in to gw") && strings.Contains(string(sess), "cancelled")
	})
	g.mu.Lock()
	stream := strings.Join(g.lines, "\n")
	g.mu.Unlock()
	if !strings.Contains(string(sess), "logged in to gw") {
		t.Errorf("the session file does not keep the login's reply:\n%s", sess)
	}
	for _, secret := range []string{key, "sk-TYPED-777"} {
		if strings.Contains(stream, secret) {
			t.Errorf("the event stream holds %s", secret)
		}
		if strings.Contains(string(sess), secret) {
			t.Errorf("the session file holds %s", secret)
		}
	}
}

// A command that runs before the engine's setup is done (its handler is
// in; the rest is not) still has its reply written to the session: the
// writer of replies is in before any handler (CI 2026-12-31, a loaded box:
// the login's reply was not in the session file).
func TestEngineCommand_ReplyKeptBeforeSetupEnds(t *testing.T) {
	gate := make(chan struct{})
	afterHandlers = func() { <-gate }
	t.Cleanup(func() { afterHandlers = nil })
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	g := newLoginRig(t)
	g.waitFor("ready", func(ev map[string]any) bool { return ev["type"] == "ready" })
	cancel := func(name string) {
		t.Helper()
		g.send(&proto.ControlCmd{ID: "slash", Action: "provider login " + name})
		ask := g.waitFor("the form", func(ev map[string]any) bool { return ev["type"] == "ask" })
		g.send(&proto.Answer{AskID: ask["ask_id"].(string), Value: loginCancel})
		g.waitFor("cancelled", func(ev map[string]any) bool { return ev["type"] == "control" && ev["id"] == "login" })
	}
	cancel("early") // the engine's setup waits at the gate
	open()
	cancel("late")
	var sess []byte
	testwait.Eventually(t, func() bool {
		sess, _ = os.ReadFile(filepath.Join(g.home, "s.jsonl"))
		return strings.Contains(string(sess), "/login late")
	})
	if !strings.Contains(string(sess), "/login early") {
		t.Fatalf("the reply before the setup's end is not in the session:\n%s", sess)
	}
}

// /skill drop <name>: the person takes off a skill the agent wears; the
// list marks the worn and names the way off.
func TestSkillControl_Drop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	sk := filepath.Join(home, ".dun", "skills", "review")
	if err := os.MkdirAll(sk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sk, "SKILL.md"), []byte("---\nname: review\ndescription: review a diff\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	h, err := harness.Start(context.Background(), harness.Config{Workspace: ws, NonInteractive: true,
		SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Exec: &harness.HostShell{Dir: ws}, WearSkills: []string{"review"}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if msg, _, _ := skillControl(h, ""); !strings.Contains(msg, "review · user — review a diff · worn") || !strings.Contains(msg, "worn: review") {
		t.Errorf("/skill: %q", msg)
	}
	msg, use, changed := skillControl(h, "drop review")
	if use != "" || !changed || !strings.Contains(msg, "took off the skill review") {
		t.Errorf("/skill drop review: %q %q %v", msg, use, changed)
	}
	if w := h.WornSkills(); len(w) != 0 {
		t.Errorf("still worn: %v", w)
	}
	if msg, _, changed = skillControl(h, "drop review"); changed || !strings.Contains(msg, "wears no skill") {
		t.Errorf("drop again: %q", msg)
	}
	if msg, _, _ = skillControl(h, ""); strings.Contains(msg, "· worn") || strings.Contains(msg, "worn: ") {
		t.Errorf("after drop: %q", msg)
	}
}
