package ctl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s, err := Listen(filepath.Join(dir, "ctl.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	tok := NewToken()
	s.Allow(tok, Caller{Session: "s1", Role: RoleParent})
	s.Handle("echo", func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
		return Text{Text: c.Role + " " + string(p)}, nil
	})
	return s, tok
}

func TestSocketMode0600(t *testing.T) {
	s, _ := testServer(t)
	st, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestCall_Tokens(t *testing.T) {
	s, tok := testServer(t)
	ctx := context.Background()
	rep, err := Call(ctx, s.Path(), Request{ID: 7, Method: "echo", Token: tok, Params: json.RawMessage(`{"a":1}`)})
	if err != nil || rep.Error != nil || rep.ID != 7 || !strings.Contains(string(rep.Result), `parent {\"a\":1}`) {
		t.Fatalf("good call: %+v %v", rep, err)
	}
	for name, req := range map[string]Request{
		"no token":      {Method: "echo"},
		"wrong token":   {Method: "echo", Token: NewToken()},
		"other session": {Method: "echo", Token: tok, Session: "s2"},
		"unknown":       {Method: "nope", Token: tok},
	} {
		rep, err := Call(ctx, s.Path(), req)
		if err != nil || rep.Error == nil || rep.Result != nil {
			t.Errorf("%s: %+v %v", name, rep, err)
		}
	}
	s.Revoke(tok)
	if rep, _ := Call(ctx, s.Path(), Request{Method: "echo", Token: tok}); rep.Error == nil {
		t.Error("a revoked token still works")
	}
}

func TestListen_TooLongFallsBack(t *testing.T) {
	dir, _ := os.MkdirTemp("", "ctl")
	defer os.RemoveAll(dir)
	long := filepath.Join(dir, strings.Repeat("x", 120), "ctl.sock")
	s, err := Listen(long, filepath.Join(dir, "run", "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.HasSuffix(s.Path(), "run/s.sock") {
		t.Errorf("path %s", s.Path())
	}
	st, _ := os.Stat(filepath.Join(dir, "run"))
	if st.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", st.Mode())
	}
}

func TestParse(t *testing.T) {
	v, p, sess, help, err := Parse([]string{"plan", "add", "fix it", "--effort", "high", "--needs", "1, 2", "--done-when=tests pass", "--session", "x"})
	if err != nil || help != "" || v.Method != "plan.add" || sess != "x" {
		t.Fatalf("%v %q %v", v, help, err)
	}
	if p["title"] != "fix it" || p["effort"] != "high" || p["done_when"] != "tests pass" || strings.Join(p["needs"].([]string), ",") != "1,2" {
		t.Errorf("params %v", p)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"plan", "add", "x"}, "--done-when is required"},
		{[]string{"plan", "close", "3"}, "--account is required"},
		{[]string{"plan", "start"}, "missing N"},
		{[]string{"plan", "frob"}, `no verb "frob"`},
		{[]string{"plan", "start", "1", "2"}, "too many arguments"},
		{[]string{"agent", "run", "--bogus", "1"}, "unknown flag --bogus"},
	} {
		if _, _, _, _, err := Parse(c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.args, err)
		}
	}
	// --help on every verb and group, from the same table.
	for _, v := range Verbs {
		args := []string{v.Name, "--help"}
		if v.Group != "" {
			args = []string{v.Group, v.Name, "--help"}
		}
		_, _, _, help, err := Parse(args)
		if err != nil || !strings.HasPrefix(help, v.Usage()) {
			t.Errorf("%v: %q %v", args, help, err)
		}
	}
	for _, g := range Groups {
		if _, _, _, help, _ := Parse([]string{g, "--help"}); !strings.Contains(help, "dunctl "+g+" ") {
			t.Errorf("group %s: %q", g, help)
		}
	}
	// dunctl --help: every verb, one usage line and one sentence each, and mcp's.
	_, _, _, help, err = Parse([]string{"--help"})
	if err != nil || strings.Count(help, "\ndunctl ") != len(Verbs)+1 || !strings.Contains(help, "\ndunctl mcp ") || strings.Contains(help, "dun plan") {
		t.Errorf("top help (%v):\n%s", err, help)
	}
	if _, _, _, _, err := Parse([]string{"frob"}); err == nil || !strings.Contains(err.Error(), `no command "frob"`) {
		t.Errorf("unknown command: %v", err)
	}
	if _, _, _, _, err := Parse(nil); err == nil || !strings.Contains(err.Error(), "dunctl plan add") {
		t.Errorf("no command: %v", err)
	}
}

// Each verb's params are a JSON Schema: names, types, required,
// descriptions; the command line's flags are made from it.
func TestVerbSchemas(t *testing.T) {
	for _, v := range Verbs {
		b, err := json.Marshal(v.Params)
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			Type       string `json:"type"`
			Properties map[string]struct {
				Type        string `json:"type"`
				Description string `json:"description"`
				Items       *struct {
					Type string `json:"type"`
				} `json:"items"`
			} `json:"properties"`
			Required []string `json:"required"`
			Extra    bool     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(b, &s); err != nil || s.Type != "object" || s.Extra || s.Required == nil {
			t.Fatalf("%s: %s %v", v.Method, b, err)
		}
		for _, p := range v.Params {
			got, ok := s.Properties[p.Name]
			if !ok || got.Type != p.Type || got.Description == "" || (p.Type == "array") != (got.Items != nil) {
				t.Errorf("%s.%s: %s", v.Method, p.Name, b)
			}
			if p.Type != "string" && p.Type != "array" && p.Type != "boolean" {
				t.Errorf("%s.%s: type %q", v.Method, p.Name, p.Type)
			}
			if f := p.flag(); f != "" && !strings.Contains(v.HelpText(), "  --"+f+" ") {
				t.Errorf("%s: --%s not in its help", v.Method, f)
			}
		}
		if v.Stdin != "" {
			if _, ok := s.Properties[v.Stdin]; !ok {
				t.Errorf("%s: stdin fills %q, not in its schema", v.Method, v.Stdin)
			}
		}
	}
	add, _ := find("plan", "add")
	b, _ := json.Marshal(add.Params)
	if !strings.Contains(string(b), `"required":["title","done_when"]`) {
		t.Errorf("plan.add required: %s", b)
	}
}

func TestRun_EndToEnd(t *testing.T) {
	s, tok := testServer(t)
	s.Handle("plan.show", func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
		return Text{Text: "shown " + string(p)}, nil
	})
	env := map[string]string{"DUN_CTL": s.Path(), "DUN_SESSION_TOKEN": tok, "DUN_SESSION": "s1"}
	var out, errb bytes.Buffer
	if code := Run([]string{"plan", "show", "2"}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if out.String() != "shown {\"id\":\"2\"}\n" {
		t.Errorf("out %q", out.String())
	}
	env["DUN_SESSION_TOKEN"] = "bad"
	out.Reset()
	if code := Run([]string{"plan", "show"}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 1 || !strings.Contains(errb.String(), "not allowed") {
		t.Errorf("bad token: %d %s", code, errb.String())
	}
}

// plan close says what it runs before the close (Announce), and a signal
// while it waits is said and exits 143, not a quiet 0 (2026-12-10: a
// close under timeout 25 printed nothing and the step stayed open).
func TestRun_CloseAnnouncesAndSaysASignal(t *testing.T) {
	s, tok := testServer(t)
	s.Handle("plan.check_command", func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
		return Text{Text: "running step 2's done-when: `make check`"}, nil
	})
	s.Handle("plan.close", func(ctx context.Context, c Caller, p json.RawMessage) (any, error) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	env := map[string]string{"DUN_CTL": s.Path(), "DUN_SESSION_TOKEN": tok, "DUN_SESSION": "s1"}
	var out, errb bytes.Buffer
	code := Run([]string{"plan", "close", "2", "--account", "x"}, func(k string) string { return env[k] }, nil, false, &out, &errb)
	e := errb.String()
	if code != 143 || !strings.HasPrefix(e, "dunctl plan close: running step 2's done-when: `make check`\n") ||
		!strings.Contains(e, "stopped by a signal") {
		t.Fatalf("code %d stderr %q", code, e)
	}
	if !strings.Contains(Help(), "--check-timeout 5m") || strings.Contains(Help(), "--check-timeout 10m") {
		t.Errorf("help shows the default: %s", Help())
	}
}

func TestSockPaths(t *testing.T) {
	p := SockPaths("20260101-000000.sub3", "/h")
	if len(p) != 2 || !strings.HasSuffix(p[0], "dun-20260101-000000/ctl.sock") || p[1] != "/h/run/20260101-000000.sock" {
		t.Errorf("%v", p)
	}
}

// Flags and verbs models guess: --title, --desc, --summary, `plan done`; a
// missing --done-when shows a whole command.
func TestParse_GuessedSpellings(t *testing.T) {
	v, p, _, _, err := Parse([]string{"plan", "add", "--title", "fix it", "--desc", "context", "--effort", "low", "--done-when", "ok"})
	if err != nil || v.Method != "plan.add" || p["title"] != "fix it" || p["body"] != "context" || p["done_when"] != "ok" {
		t.Errorf("%v %v %v", v.Method, p, err)
	}
	if _, p, _, _, err := Parse([]string{"plan", "add", "t", "--summary", "s", "--done-when", "ok"}); err != nil || p["body"] != "s" || p["title"] != "t" {
		t.Errorf("%v %v", p, err)
	}
	v, p, _, _, err = Parse([]string{"plan", "done", "2", "--account", "x"})
	if err != nil || v.Method != "plan.close" || p["id"] != "2" {
		t.Errorf("done: %v %v %v", v.Method, p, err)
	}
	_, _, _, _, err = Parse([]string{"plan", "add", "t"})
	if err == nil || !strings.Contains(err.Error(), "Example: dunctl plan add") || !strings.Contains(err.Error(), "--done-when") {
		t.Errorf("no example: %v", err)
	}
	if _, _, _, _, err = Parse([]string{"plan", "add", "--effort", "low", "--done-when", "x"}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("no title: %v", err)
	}
}

// plan import: the file is positional, --replace takes no value.
func TestParse_PlanImport(t *testing.T) {
	v, p, _, _, err := Parse([]string{"plan", "import", "seed.md", "--replace"})
	if err != nil || v.Method != "plan.import" || p["path"] != "seed.md" || p["replace"] != true {
		t.Fatalf("%v %v %v", v.Method, p, err)
	}
	if _, p, _, _, err := Parse([]string{"plan", "import", "--replace=false", "x.md"}); err != nil || p["replace"] != false || p["path"] != "x.md" {
		t.Errorf("--replace=false: %v %v", p, err)
	}
	if _, p, _, _, err := Parse([]string{"plan", "reopen", "2", "--reason", "fails"}); err != nil || p["id"] != "2" || p["reason"] != "fails" {
		t.Errorf("reopen: %v %v", p, err)
	}
	if !strings.Contains(Help(), "dunctl plan import [<file>] [--replace]") {
		t.Errorf("help:\n%s", Help())
	}
}

// dunctl plan import <file>: the file is read on the caller's side and sent
// as text, with its absolute path.
func TestRun_PlanImportReadsFile(t *testing.T) {
	s, tok := testServer(t)
	var got map[string]any
	s.Handle("plan.import", func(_ context.Context, _ Caller, p json.RawMessage) (any, error) {
		_ = json.Unmarshal(p, &got)
		return Text{Text: "ok"}, nil
	})
	f := filepath.Join(t.TempDir(), "seed.md")
	if err := os.WriteFile(f, []byte("# Plan: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DUN_CTL": s.Path(), "DUN_SESSION_TOKEN": tok, "DUN_SESSION": "s1"}
	var out, errb strings.Builder
	if code := Run([]string{"plan", "import", f}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if got["text"] != "# Plan: x\n" || got["path"] != f {
		t.Errorf("sent %v", got)
	}
	if code := Run([]string{"plan", "import", f + ".none"}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 1 {
		t.Errorf("a missing file: exit %d", code)
	}
}

func TestCancelOnDisconnect(t *testing.T) {
	s, tok := testServer(t)
	seen := make(chan error, 1)
	started := make(chan struct{})
	s.Handle("slow", func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		close(started)
		select {
		case <-ctx.Done():
			seen <- ctx.Err()
		case <-time.After(5 * time.Second):
			seen <- nil
		}
		return Text{}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, _ = Call(ctx, s.Path(), Request{Method: "slow", Token: tok})
	if err := <-seen; err == nil {
		t.Fatal("handler did not see the disconnect")
	}
}

func TestCancelOnClose(t *testing.T) {
	s, tok := testServer(t)
	seen := make(chan error, 1)
	started := make(chan struct{})
	s.Handle("slow", func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		close(started)
		<-ctx.Done()
		seen <- ctx.Err()
		return Text{}, nil
	})
	go Call(context.Background(), s.Path(), Request{Method: "slow", Token: tok})
	<-started
	s.Close()
	select {
	case <-seen:
	case <-time.After(3 * time.Second):
		t.Fatal("no cancel on Close")
	}
}

func TestMethodTimeouts(t *testing.T) {
	s, tok := testServer(t)
	dl := make(chan time.Duration, 3)
	h := func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		d, ok := ctx.Deadline()
		if !ok {
			dl <- 0
		} else {
			dl <- time.Until(d)
		}
		return Text{}, nil
	}
	s.HandleWith("m", MethodOpts{Default: 40 * time.Second, Max: 60 * time.Second}, h)
	call := func(ms int64) time.Duration {
		if _, err := Call(context.Background(), s.Path(), Request{Method: "m", Token: tok, TimeoutMS: ms}); err != nil {
			t.Fatal(err)
		}
		return <-dl
	}
	if d := call(0); d < 30*time.Second || d > 40*time.Second {
		t.Errorf("default: %v", d)
	}
	if d := call(10_000); d < 5*time.Second || d > 10*time.Second {
		t.Errorf("override: %v", d)
	}
	if d := call(600_000); d > 60*time.Second || d < 50*time.Second {
		t.Errorf("capped: %v", d)
	}
}

func TestHandlerDeadlineEnds(t *testing.T) {
	s, tok := testServer(t)
	s.HandleWith("w", MethodOpts{Default: 50 * time.Millisecond}, func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	rep, err := Call(context.Background(), s.Path(), Request{Method: "w", Token: tok})
	if err != nil || rep.Error == nil || !strings.Contains(rep.Error.Message, "deadline") {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestVerbWait(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	v := Verb{}
	if v.Wait(env("")) != DefaultTimeout || (Verb{Timeout: time.Second}).Wait(env("")) != time.Second {
		t.Error("defaults")
	}
	if v.Wait(env("90")) != 90*time.Second || v.Wait(env("5m")) != 5*time.Minute {
		t.Error("override")
	}
}

func TestLargeReply(t *testing.T) {
	s, tok := testServer(t)
	big := strings.Repeat("x", 5<<20)
	s.Handle("big", func(context.Context, Caller, json.RawMessage) (any, error) { return Text{Text: big}, nil })
	rep, err := Call(context.Background(), s.Path(), Request{Method: "big", Token: tok})
	if err != nil || rep.Error != nil || rep.V != ProtocolVersion {
		t.Fatalf("%v %+v", err, rep.Error)
	}
	var tx Text
	if json.Unmarshal(rep.Result, &tx); len(tx.Text) != len(big) {
		t.Errorf("got %d bytes", len(tx.Text))
	}
	// the server's cap: an error reply, not a dropped line
	s2, tok2 := testServer(t)
	s2.SetLimits(0, 1<<20)
	s2.Handle("big", func(context.Context, Caller, json.RawMessage) (any, error) { return Text{Text: big}, nil })
	rep, err = Call(context.Background(), s2.Path(), Request{Method: "big", Token: tok2})
	if err != nil || rep.Error == nil || !strings.Contains(rep.Error.Message, "reply over") || rep.Error.Code != CodeTooLarge {
		t.Fatalf("server cap: %v %+v", err, rep)
	}
	// the client's cap
	_, err = CallMax(context.Background(), s.Path(), Request{Method: "big", Token: tok}, 1<<20)
	if err == nil || !strings.Contains(err.Error(), "reply over") {
		t.Fatalf("client cap: %v", err)
	}
}

func TestRequestOverLimit(t *testing.T) {
	s, tok := testServer(t)
	p, _ := json.Marshal(strings.Repeat("y", 2<<20))
	rep, err := Call(context.Background(), s.Path(), Request{Method: "echo", Token: tok, Params: p})
	if err == nil && (rep.Error == nil || !strings.Contains(rep.Error.Message, "request over") || rep.Error.Code != CodeBadRequest) {
		t.Fatalf("%+v", rep)
	}
}

// A client that half-closes (shutdown SHUT_WR) after its request still
// gets the reply: only a full close is a disconnect (Linux; elsewhere a
// half-close is one, docs "Timeouts and cancellation").
func TestHalfCloseIsNotDisconnect(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("half-close is a disconnect off Linux")
	}
	s, tok := testServer(t)
	s.Handle("slow", func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(700 * time.Millisecond):
			return Text{Text: "done"}, nil
		}
	})
	c, err := net.Dial("unix", s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b, _ := json.Marshal(Request{Method: "slow", Token: tok})
	if _, err := c.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := c.(*net.UnixConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var rep Reply
	if json.Unmarshal(line, &rep) != nil || rep.Error != nil || !strings.Contains(string(rep.Result), "done") {
		t.Errorf("reply after a half-close: %s", line)
	}
}

// dunctl ask --detail belongs to the --option before it: the list lines
// up with the options, "" for one with none; a detail with no option
// before it, or a second for the same option, is refused.
func TestParse_AskDetail(t *testing.T) {
	_, p, _, _, err := Parse([]string{"ask", "Which?", "--option", "a", "--option", "b", "--detail", "b's tradeoff", "--option", "c", "--closed"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p["details"].([]string), []string{"", "b's tradeoff"}) || p["closed"] != true {
		t.Errorf("params %#v", p)
	}
	for _, args := range [][]string{
		{"ask", "Which?", "--detail", "x", "--option", "a"},
		{"ask", "Which?", "--option", "a", "--detail", "x", "--detail", "y"},
	} {
		if _, _, _, _, err := Parse(args); err == nil || !strings.Contains(err.Error(), "--option") {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// dunctl ask: --option and --recommend repeat, each value whole (commas
// kept); --timeout is the client's wait.
func TestParse_Ask(t *testing.T) {
	v, p, _, _, err := Parse([]string{"ask", "Which?", "--option", "Yes, for this project", "--option", "No", "--recommend", "No", "--multi", "--timeout", "5m"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Method != "ask" || p["question"] != "Which?" || p["multi"] != true ||
		!slices.Equal(p["options"].([]string), []string{"Yes, for this project", "No"}) || !slices.Equal(p["recommended"].([]string), []string{"No"}) {
		t.Errorf("params %#v", p)
	}
	none := func(string) string { return "" }
	if w := v.WaitFor(p, none); w != 5*time.Minute+waitMargin {
		t.Errorf("wait %s", w)
	}
	if w := v.WaitFor(map[string]any{}, none); w != AskWait {
		t.Errorf("wait with no --timeout %s", w)
	}
	if u := v.Usage(); !strings.Contains(u, `[--option "<choice>"]…`) || !strings.Contains(u, "[--multi]") {
		t.Errorf("usage %s", u)
	}
}

// plan add takes --files, --risks and --note (aliases: --risk, --file).
func TestParse_PlanAddContract(t *testing.T) {
	_, p, _, _, err := Parse([]string{"plan", "add", "--title", "t", "--note", "ctx", "--risks", "slow", "--files", "a.go,pkg/", "--done-when", "`go test`"})
	if err != nil || p["body"] != "ctx" || p["risks"] != "slow" || p["title"] != "t" {
		t.Fatalf("%v %v", p, err)
	}
	if f, _ := p["files"].([]string); len(f) != 2 || f[0] != "a.go" {
		t.Errorf("files: %#v", p["files"])
	}
	if _, p, _, _, err = Parse([]string{"plan", "add", "t", "--risk", "r", "--file", "x.go", "--done-when", "ok"}); err != nil || p["risks"] != "r" {
		t.Errorf("aliases: %v %v", p, err)
	}
}

// A group with a Default verb runs it when no verb is named (`dunctl
// loop`); --help is still the group's, and a group without one still asks
// for a verb.
func TestParse_GroupDefault(t *testing.T) {
	v, _, sess, help, err := Parse([]string{"loop"})
	if err != nil || help != "" || v.Method != "loop.ls" {
		t.Fatalf("dunctl loop: %s %q %v", v.Method, help, err)
	}
	if v, _, sess, _, err = Parse([]string{"loop", "--session", "s2"}); err != nil || v.Method != "loop.ls" || sess != "s2" {
		t.Errorf("dunctl loop --session: %s %q %v", v.Method, sess, err)
	}
	if _, _, _, help, _ = Parse([]string{"loop", "--help"}); !strings.Contains(help, "dunctl loop next <interval>") {
		t.Errorf("group help: %q", help)
	}
	if v, p, _, _, err := Parse([]string{"loop", "next", "15m", "--reason", "build"}); err != nil || v.Method != "loop.next" || p["interval"] != "15m" || p["reason"] != "build" {
		t.Errorf("loop next: %s %v %v", v.Method, p, err)
	}
	if _, _, _, _, err := Parse([]string{"loop", "next"}); err == nil || !strings.Contains(err.Error(), "missing <interval>") {
		t.Errorf("loop next alone: %v", err)
	}
	// `dunctl loop gate` is real: the session's own gate, the model's.
	if v, p, _, _, err := Parse([]string{"loop", "gate", "make check"}); err != nil || v.Method != "loop.gate" || p["gate"] != "make check" {
		t.Errorf("loop gate: %s %v %v", v.Method, p, err)
	}
	if v, p, _, _, err := Parse([]string{"loop", "gate", ""}); err != nil || v.Method != "loop.gate" || p["gate"] != "" {
		t.Errorf("loop gate '' (removes it): %s %v %v", v.Method, p, err)
	}
	// `dunctl loop set` is real: the model's own new loop.
	if v, p, _, _, err := Parse([]string{"loop", "set", "check the deploy", "--every", "15m", "--reason", "build"}); err != nil || v.Method != "loop.set" || p["text"] != "check the deploy" || p["every"] != "15m" || p["reason"] != "build" {
		t.Errorf("loop set: %s %v %v", v.Method, p, err)
	}
	// A plan firing takes no prompt (the engine refuses a prompt loop
	// without one: TestLoop_Set).
	if v, p, _, _, err := Parse([]string{"loop", "set", "--plan", "--step", "4", "--every", "15m"}); err != nil || v.Method != "loop.set" || p["plan"] != true || p["step"] != "4" {
		t.Errorf("loop set --plan: %s %v %v", v.Method, p, err)
	}
	// A --gate flag on the other loop verbs is still refused, saying where
	// the gate rides and that a person's stands.
	for _, args := range [][]string{{"loop", "next", "5m", "--gate", "make check"}, {"loop", "--gate=x"}} {
		if _, _, _, _, err := Parse(args); err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), "dunctl loop gate") || !strings.Contains(err.Error(), "stands") {
			t.Errorf("%q: %v", args, err)
		}
	}
	for line, want := range map[string]string{"session": "session.show", "session parent": "session.parent", "sessions": "sessions"} {
		if v, _, _, _, err := Parse(strings.Fields(line)); err != nil || v.Method != want {
			t.Errorf("%s: %s %v", line, v.Method, err)
		}
	}
	if _, _, _, help, err := Parse([]string{"plan"}); err != nil || !strings.Contains(help, "dunctl plan add") {
		t.Errorf("plan alone: %q %v", help, err)
	}
	if _, _, _, _, err := Parse([]string{"plan", "--id", "1"}); err == nil || !strings.Contains(err.Error(), `no verb "--id"`) {
		t.Errorf("plan --id: %v", err)
	}
}
