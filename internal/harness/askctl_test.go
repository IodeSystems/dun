package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// gotAsk is one question Config.Ask was given.
type gotAsk struct {
	q, callID string
	opts, rec []string
	multi     bool
	noCustom  bool
	extra     AskExtra
}

// askHarness is an interactive root whose Ask records and answers ans.
func askHarness(t *testing.T, ans string, opts ...func(*Config)) (*Harness, *[]gotAsk) {
	t.Helper()
	var mu sync.Mutex
	var got []gotAsk
	h, _ := harness(t, append(opts, func(c *Config) {
		c.NonInteractive = false
		c.Ask = func(ctx context.Context, q string, opts []string, multi, noCustom bool, rec []string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			g := gotAsk{q: q, opts: opts, rec: rec, multi: multi, noCustom: noCustom, extra: AskExtraFrom(ctx)}
			if tc := CallFrom(ctx); tc != nil {
				g.callID = tc.ID
			}
			got = append(got, g)
			return ans, nil
		}
	})...)
	return h, &got
}

func TestAskWords(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		cmd  string
		want []string
	}{
		{`dunctl ask "Which db?" --option 'Postgres, managed' --option SQLite`, []string{"dunctl", "ask", "Which db?", "--option", "Postgres, managed", "--option", "SQLite"}},
		{`dunctl ask "say \"hi\" \$x" --multi`, []string{"dunctl", "ask", `say "hi" $x`, "--multi"}},
		{`dunctl ask it\'s`, []string{"dunctl", "ask", "it's"}},
		{`dunctl ask "q" && rm -rf x`, nil},
		{`dunctl ask "$Q"`, nil},
		{"dunctl ask q\ndunctl ask r", nil},
		{`dunctl ask q > out`, nil},
		{`dunctl ask 'open`, nil},
		{`dunctl ask *`, nil},
	} {
		got, ok := askWords(c.cmd)
		if ok != (c.want != nil) || (ok && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%q: %q %v, want %q", c.cmd, got, ok, c.want)
		}
	}
	if _, ok := askCall(`{"command":"echo dunctl ask q"}`); ok {
		t.Error("not dunctl ask, taken")
	}
	if _, ok := askCall(`{"command":"dunctl plan show"}`); ok {
		t.Error("another verb, taken")
	}
}

// A bash call that is only dunctl ask is the person's question, asked with
// the call (its id rides ctx); the answer is the call's output.
func TestAsk_RootBash(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "Postgres, managed")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --option 'Postgres, managed' --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`})
	if out != "Postgres, managed\n" {
		t.Errorf("output %q", out)
	}
	want := gotAsk{q: "Which db?", opts: []string{"Postgres, managed", "SQLite"}, rec: []string{"SQLite"}, extra: AskExtra{Skip: true}}
	if len(*got) != 1 {
		t.Fatalf("asked %+v", *got)
	}
	g := (*got)[0]
	g.callID = ""
	if b := g.extra.Brief; b == nil || b.TLDR != "t" || len(b.Options) != 2 || b.Options[0].Pros != "p" || b.Files[0] != "f.go" {
		t.Errorf("brief %+v", b)
	}
	g.extra.Brief = nil
	if !reflect.DeepEqual(g, want) {
		t.Errorf("asked %+v, want %+v", g, want)
	}
	// Not fit to show: back to the model, the person sees nothing.
	for cmd, msg := range map[string]string{
		`dunctl ask "Which?"`:                       "--option",
		`dunctl ask "Which?" --option a --option b`: "--recommend",
		`dunctl ask "Which?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend c --tldr t --why w --file f.go`:               "exactly as written",
		`dunctl ask "Which?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go --recommend b`: "recommend one",
	} {
		out := fileCall(t, h, "bash", map[string]any{"command": cmd})
		if !strings.Contains(out, msg) || !strings.Contains(out, "[exit: status 1]") {
			t.Errorf("%s: %q, want %q", cmd, out, msg)
		}
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask --help`}); !strings.Contains(out, "--option") {
		t.Errorf("help: %q", out)
	}
	if len(*got) != 1 {
		t.Errorf("an unfit question reached the person: %+v", *got)
	}
}

// --multi: one line per pick (an option may hold a comma), then the
// person's own words, marked; one recommendation at most, as for one
// answer, and none is fine.
func TestAsk_Multi(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "lint, fix, tests, and the docs too")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which to run?" --multi --option "lint, fix" --pros p --cons c --risks none --option lint --pros p --cons c --risks none --option tests --pros p --cons c --risks none --recommend tests --tldr t --why w --file f.go`})
	if out != "lint, fix\ntests\n"+askOwnWords+"and the docs too\n" {
		t.Errorf("output %q", out)
	}
	if g := (*got)[0]; !g.multi || !reflect.DeepEqual(g.rec, []string{"tests"}) {
		t.Errorf("asked %+v", g)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which to run?" --multi --option lint --pros p --cons c --risks none --option tests --pros p --cons c --risks none --recommend tests --tldr t --why w --file f.go --recommend lint`})
	if !strings.Contains(out, "recommend one") || !strings.Contains(out, "[exit: status 1]") {
		t.Errorf("two recommended: %q", out)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which to run?" --multi --option lint --pros p --cons c --risks none --option tests --pros p --cons c --risks none --tldr t --why w --file f.go`}); strings.Contains(out, "exit: status") {
		t.Errorf("multi with none recommended: %q", out)
	}
}

// The socket (dunctl run inside a longer command): the same question, not
// replayable; a stop while it is open says the ask was lost.
func TestAsk_Socket(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "b")
	out, msg := ctlCall(t, h, h.control.token, "ask", briefed(map[string]any{"question": "q?", "options": []string{"a", "b"}, "recommended": []string{"a"}}))
	if msg != "" || out != "b" || len(*got) != 1 || (*got)[0].callID != "" {
		t.Fatalf("socket ask: %q %q %+v", out, msg, *got)
	}
	h.cfg.Ask = func(context.Context, string, []string, bool, bool, []string) (string, error) { return "", ErrSuspended }
	if _, msg := ctlCall(t, h, h.control.token, "ask", briefed(map[string]any{"question": "q?", "options": []string{"a", "b"}, "recommended": []string{"a"}})); !strings.Contains(msg, "the ask was lost") {
		t.Errorf("suspended over the socket: %q", msg)
	}
}

// --timeout: no answer in time is told as a skip: decide yourself.
func TestAsk_Timeout(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) {
		c.NonInteractive = false
		c.Ask = func(ctx context.Context, _ string, _ []string, _, _ bool, _ []string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}
	})
	start := time.Now()
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "q?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go --timeout 100ms`})
	if out != "no answer in 100ms: "+askSkippedTold+"\n" { // an ask past its timeout would hang to the test's deadline
		t.Errorf("timeout: %q after %s", out, time.Since(start))
	}
}

// --timeout's deadline reaches the engine's ask (proto.Ask.Deadline); a
// question with none has no deadline.
func TestAsk_DeadlineToEngine(t *testing.T) {
	parallel(t)
	var got []bool
	var at time.Time
	h, _ := harness(t, func(c *Config) {
		c.NonInteractive = false
		c.Ask = func(ctx context.Context, _ string, _ []string, _, _ bool, _ []string) (string, error) {
			dl, ok := AskDeadlineFrom(ctx)
			got = append(got, ok)
			if ok {
				at = dl
			}
			return "a", nil
		}
	})
	start := time.Now()
	fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "q?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go --timeout 2m`})
	fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "r?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go`})
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("deadlines: %v", got)
	}
	if d := at.Sub(start); d < 2*time.Minute-time.Second || d > 2*time.Minute+5*time.Second {
		t.Errorf("deadline %s after the call", d)
	}
}

// A non-interactive session has no one to ask: the model is told to decide.
func TestAsk_NonInteractive(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "q?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go`})
	if !strings.Contains(out, "non-interactive") {
		t.Errorf("%q", out)
	}
}

const askCmd = `{"command":"dunctl ask \"which one?\" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go"}`

func startReplayHarness(t *testing.T, r *replayRunner, ws, sf string, ask AskFunc) *Harness {
	t.Helper()
	cfg := Config{Workspace: ws, Servers: []mcpserver.Server{}, Client: r, Exec: &HostShell{Dir: ws},
		SessionFile: sf, SettleDelay: -1, Ask: ask}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// dund's restart (the engine's stop) while dunctl ask waits: the bash call
// gets no result, the next engine asks the same question again (same ask
// id, same call id), and the answer is that bash call's result.
func TestAsk_AcrossRestart(t *testing.T) {
	parallel(t)
	testHome(t)
	testUserHome(t)
	ws := t.TempDir()
	r := &replayRunner{call: nudgeCall("q1", "bash", askCmd)}
	sf := testSessionFile(t, t.TempDir())
	var seen []seenAsk
	h := startReplayHarness(t, r, ws, sf, suspendAsk(&seen))
	if _, err := h.Ask(context.Background(), "go now"); !errors.Is(err, ErrSuspended) {
		t.Fatalf("turn ended %v, want ErrSuspended", err)
	}
	if got := resultFor(t, h, "q1"); len(got) != 0 {
		t.Fatalf("the suspended call has a result: %+v", got)
	}
	h.Close()
	if len(seen) != 1 || seen[0].callID != "q1" || seen[0].askID == "" || seen[0].q != "which one?" {
		t.Fatalf("asked %+v", seen)
	}
	if !QuestionPending(sf) {
		t.Fatal("QuestionPending false after the stop")
	}
	first := seen[0]

	seen = nil
	h = startReplayHarness(t, r, ws, sf, answerAsk(&seen, "b"))
	defer h.Close()
	if p := h.PendingReplay(); p == nil || p.Tool != "bash" || p.AskID != first.askID {
		t.Fatalf("pending %+v", p)
	}
	res, ran, err := h.Replay(context.Background())
	if !ran || err != nil {
		t.Fatalf("replay ran %v err %v", ran, err)
	}
	if len(seen) != 1 || seen[0] != first {
		t.Fatalf("asked again %+v, want %+v", seen, first)
	}
	if got := resultFor(t, h, "q1"); len(got) != 1 || got[0].Content != "b\n" || got[0].ToolName != "bash" {
		t.Fatalf("result %+v", got)
	}
	if res.Reply != "got: b\n" {
		t.Errorf("reply %q", res.Reply)
	}
	if QuestionPending(sf) {
		t.Error("still pending after the answer")
	}
}

// An interrupt while dunctl ask waits cancels it: the call's result says
// so, and the question is not pending.
func TestAsk_InterruptCancels(t *testing.T) {
	parallel(t)
	testHome(t)
	testUserHome(t)
	ws := t.TempDir()
	r := &replayRunner{call: nudgeCall("q1", "bash", askCmd)}
	sf := testSessionFile(t, t.TempDir())
	asked := make(chan struct{})
	var h *Harness
	h = startReplayHarness(t, r, ws, sf, func(ctx context.Context, _ string, _ []string, _, _ bool, _ []string) (string, error) {
		close(asked)
		<-ctx.Done()
		return "", ctx.Err()
	})
	defer h.Close()
	go func() {
		<-asked
		h.Interrupt("")
	}()
	if _, err := h.Ask(context.Background(), "go now"); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("turn ended %v, want ErrInterrupted", err)
	}
	got := resultFor(t, h, "q1")
	if len(got) != 1 || !strings.Contains(strings.ToLower(got[0].Content), "interrupt") {
		t.Fatalf("result %+v", got)
	}
	if QuestionPending(sf) {
		t.Error("pending after the cancel")
	}
}

func TestSplitPicks(t *testing.T) {
	parallel(t)
	opts := []string{"a", "a, b", "c"}
	for ans, want := range map[string][]string{
		"a, b":         {"a, b"},
		"a, c":         {"a", "c"},
		"a, b, c, zzz": {"a, b", "c", "zzz"},
		"my own words": {"my own words"},
		"":             nil,
	} {
		if got := splitPicks(ans, opts); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q, want %q", ans, got, want)
		}
	}
}

// dunctl ask inside a longer command runs the binary: the socket asks the
// same question and the command prints the answer.
func TestAsk_ThroughBinary(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "x, y", withDun(t))
	out := fileCall(t, h, "bash", map[string]any{"command": `echo start; dunctl ask "q?" --multi --option "x, y" --pros p --cons c --risks none --option z --pros p --cons c --risks none --recommend z --tldr t --why w --file f.go; echo code=$?`})
	if !strings.Contains(out, "start\nx, y\ncode=0") {
		t.Errorf("output %q", out)
	}
	if len(*got) != 1 || !reflect.DeepEqual((*got)[0].opts, []string{"x, y", "z"}) || !(*got)[0].multi || (*got)[0].callID != "" {
		t.Errorf("asked %+v", *got)
	}
}

// The clients are told a lone `dunctl ask` as an ask_user call (the ask
// panel and the question row are its row, no bash row), live and in
// history; any other bash call, and an ask that is refused, stay bash.
func TestAsk_ToldAsAskUser(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	var starts []ToolStart
	var ends []ToolEnd
	h, _ := harness(t, func(c *Config) {
		c.NonInteractive = false
		c.Ask = func(context.Context, string, []string, bool, bool, []string) (string, error) { return "SQLite", nil }
		c.OnToolStart = func(s ToolStart) { mu.Lock(); starts = append(starts, s); mu.Unlock() }
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	})
	fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`})
	fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which?"`}) // refused: needs options
	fileCall(t, h, "bash", map[string]any{"command": `echo hi`})
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 3 || len(ends) != 3 {
		t.Fatalf("starts %+v ends %+v", starts, ends)
	}
	if starts[0].Tool != "ask_user" || ends[0].Tool != "ask_user" || starts[0].Args["question"] != "Which db?" ||
		!reflect.DeepEqual(starts[0].Args["options"], []string{"Postgres", "SQLite"}) || !reflect.DeepEqual(starts[0].Args["recommended"], []string{"SQLite"}) {
		t.Errorf("lone ask: %+v %+v", starts[0], ends[0])
	}
	if starts[1].Tool != "exec" || starts[2].Tool != "exec" {
		t.Errorf("other calls: %+v %+v", starts[1], starts[2])
	}
	// History (a resume) tells it the same way, and its result by its call.
	names := h.clientNames("")
	items := historyItems([]agent.Entry{
		{Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "c1", Content: `{"command":"dunctl ask \"Which db?\" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go"}`},
		{Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "c1", Content: "a\n"},
		{Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "c2", Content: `{"command":"echo hi"}`},
		{Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "c2", Content: "hi\n"},
	}, names)
	if len(items) != 4 || items[0].Tool != "ask_user" || items[0].Args["question"] != "Which db?" ||
		items[1].Tool != "ask_user" || items[2].Tool != "exec" || items[3].Tool != "exec" {
		t.Errorf("history: %+v", items)
	}
}

// carlAsk is the call Carl's session stood on (2026-12-17): --detail per
// option, --recommend, commas inside the quotes.
const carlAsk = `dunctl ask "Which repos should get a Makefile and bin/doctor so an Ubuntu Docker image with Go installed can bring them up?" --option "samapi, tileapi and chromeapi" --detail "pros: all three get make doctor / make dev; cons: three repos to write and verify; risk: none." --option "samapi only" --detail "pros: smallest change; cons: tileapi and chromeapi stay without a Makefile." --risks "the other two drift" --recommend "samapi, tileapi and chromeapi" --tldr "Three repos lack a Makefile; one pass fixes all." --why "the image needs all three" --file samapi/Makefile`

// Carl's call is plain dunctl ask: answered in this process (no socket),
// asked with its details and recommendation, and told to clients as
// ask_user; over the socket (dunctl inside a longer command) the same
// params ask the same question.
func TestAsk_CarlsCall(t *testing.T) {
	parallel(t)
	w, ok := askWords(carlAsk)
	if !ok || len(w) != 21 || w[4] != "samapi, tileapi and chromeapi" || w[14] != "samapi, tileapi and chromeapi" {
		t.Fatalf("words %q %v", w, ok)
	}
	h, got := askHarness(t, "samapi only")
	if out := fileCall(t, h, "bash", map[string]any{"command": carlAsk}); out != "samapi only\n" {
		t.Errorf("in-process output %q", out)
	}
	opts := []string{"samapi, tileapi and chromeapi", "samapi only"}
	if len(*got) != 1 || !reflect.DeepEqual((*got)[0].opts, opts) || !reflect.DeepEqual((*got)[0].rec, opts[:1]) ||
		len((*got)[0].extra.Details) != 2 || !strings.HasPrefix((*got)[0].extra.Details[1], "pros: smallest change;") {
		t.Fatalf("asked %+v", *got)
	}
	args, ok := h.askClient("bash", `{"command":`+strconv.Quote(carlAsk)+`}`)
	if !ok || !reflect.DeepEqual(args["options"], opts) || len(args["details"].([]string)) != 2 {
		t.Errorf("told as %v %v", args, ok)
	}
	_, params, _, _, err := ctl.Parse(w[1:])
	if err != nil {
		t.Fatal(err)
	}
	if out, msg := ctlCall(t, h, h.control.token, "ask", params); msg != "" || out != "samapi only" || len(*got) != 2 {
		t.Errorf("socket: %q %q %+v", out, msg, *got)
	}
}

// dund's snapshot reads history from the file (SessionHistory, no
// harness): a lone dunctl ask in flight is told as ask_user there too, as
// the live event told it; one that asked no one stays bash.
func TestAsk_FileHistoryAsAskUser(t *testing.T) {
	parallel(t)
	sf := testSessionFile(t, t.TempDir())
	st, err := openSessionStore(sf)
	if err != nil {
		t.Fatal(err)
	}
	call := func(id, cmd string) agent.Entry {
		b, _ := json.Marshal(map[string]any{"command": cmd})
		return agent.Entry{ID: "e" + id, Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: id, Content: string(b), CreatedAt: int64(len(id)) * 10}
	}
	for _, e := range []agent.Entry{
		{ID: "u", Kind: agent.KindUser, Content: "go", CreatedAt: 0},
		call("c1", `dunctl ask "Which?" --option a --pros p --cons c --risks none --option b --pros p --cons c --risks none --recommend a --tldr t --why w --file f.go`),
		{ID: "r1", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "c1", Content: "dunctl ask: no one to ask: …\n[exit: status 1]", CreatedAt: 25},
		call("c22", carlAsk), // in flight: no result
	} {
		if err := st.Append(context.Background(), "dun", e); err != nil {
			t.Fatal(err)
		}
	}
	items := SessionHistory(sf)
	var tools []string
	for _, it := range items {
		if it.Kind == "tool_call" {
			tools = append(tools, it.Tool)
		}
	}
	if !reflect.DeepEqual(tools, []string{"exec", "ask_user"}) {
		t.Fatalf("calls told as %v: %+v", tools, items)
	}
	var last HistoryItem
	for _, it := range items {
		if it.Kind == "tool_call" && it.CallID == "c22" {
			last = it
		}
	}
	if last.Args["question"] != "Which repos should get a Makefile and bin/doctor so an Ubuntu Docker image with Go installed can bring them up?" ||
		!reflect.DeepEqual(last.Args["recommended"], []string{"samapi, tileapi and chromeapi"}) {
		t.Errorf("args %+v", last.Args)
	}
}

// briefed is socket ask params with a briefing: a tl;dr, each option's
// pros, cons and risks, why and a file.
func briefed(m map[string]any) map[string]any {
	opts, _ := m["options"].([]string)
	var pros, cons, risks []string
	for range opts {
		pros, cons, risks = append(pros, "p"), append(cons, "c"), append(risks, "none")
	}
	m["pros"], m["cons"], m["risks"] = pros, cons, risks
	m["tldr"], m["why"], m["files"] = "t", "w", []string{"f.go"}
	return m
}

// An ask without its briefing is refused before anyone is asked, saying
// exactly what to add in dunctl ask's flags; ten items as options are
// refused with the one-item form; a --detail written "pros: …; cons: …;
// risks: …" is the option's briefing.
func TestAsk_BriefRequired(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "a")
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --option a --pros p --cons c --risks none --option b --recommend a`})
	for _, want := range []string{"needs a briefing", "--tldr", `for option "b": --pros, --cons, --risks`, "--why", "--link or --file", "[exit: status 1]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, `option "a"`) || strings.Contains(out, "`") {
		t.Errorf("a is complete, and the words are dunctl's: %s", out)
	}
	cmd := `dunctl ask "Which PRs?" --tldr t --why w --link https://x/y`
	for i := 1; i <= 6; i++ {
		cmd += fmt.Sprintf(" --option %c --pros p --cons c --risks none", 'a'+i-1)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": cmd + " --recommend a"})
	if !strings.Contains(out, "Triage these N: approve my plan for each?") || !strings.Contains(out, "--why") {
		t.Errorf("six items: %s", out)
	}
	if len(*got) != 0 {
		t.Fatalf("asked %+v", *got)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --tldr t --why w --file f.go ` +
		`--option a --detail "pros: small; cons: slow; risk: none" --option b --detail "pros: fast; cons: big; risks: lock-in" --recommend a`})
	if out != "a\n" || len(*got) != 1 {
		t.Fatalf("details as the briefing: %q", out)
	}
	if b := (*got)[0].extra.Brief; b == nil || b.Options[1].Risks != "lock-in" || b.Options[0].Pros != "small" {
		t.Fatalf("brief %+v", b)
	}
}

// A reply in the chat (the engine's ask returns it as AskReplied and the
// words) is the call's output as is, in both forms: the whole-command
// dunctl ask the engine answers, and the socket's; never split into picks
// nor marked as own words; the person's row shows their words.
func TestAsk_ChatReply(t *testing.T) {
	parallel(t)
	reply := AskReplied + "what would Postgres cost, managed?"
	h, _ := askHarness(t, reply)
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which db?" --multi --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`})
	if out != reply+"\n" {
		t.Errorf("whole command: %q", out)
	}
	got, msg := ctlCall(t, h, h.control.token, "ask", briefed(map[string]any{"question": "q?", "options": []string{"a", "b"}, "recommended": []string{"a"}}))
	if msg != "" || got != reply {
		t.Errorf("socket: %q %q", got, msg)
	}
	if shown := askAnswerShown(reply + "\n"); shown != "what would Postgres cost, managed?\n" {
		t.Errorf("shown %q", shown)
	}
}
