package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/proto"
)

var sessionsNow = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

// sessionsDundDown is a dund that cannot be reached.
func sessionsDundDown() ([]proto.SessionSummary, error) { return nil, errors.New("no socket") }

// sessionsWorkspace registers a workspace and writes one transcript per ask
// into its session directory: id -> the user's asks, in order. mod sets the
// file's modification time (the last activity of a saved session).
func sessionsWorkspace(t *testing.T, ids map[string][]string, mod map[string]time.Time) string {
	t.Helper()
	ws := t.TempDir()
	if _, err := project.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	dir := harness.RootDir(ws)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, asks := range ids {
		var b strings.Builder
		b.WriteString(`{"Kind":"notification","Content":"note"}` + "\n")
		for _, a := range asks {
			e, _ := json.Marshal(map[string]string{"Kind": "user", "Content": a})
			b.Write(e)
			b.WriteString("\n" + `{"Kind":"assistant","Content":"ok"}` + "\n")
		}
		p := filepath.Join(dir, id+".jsonl")
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		if m, ok := mod[id]; ok {
			os.Chtimes(p, m, m)
		}
	}
	return ws
}

func runSessions(t *testing.T, o sessionsOpts) (out, errs string, rc int) {
	t.Helper()
	var ob, eb bytes.Buffer
	if o.now.IsZero() {
		o.now = sessionsNow
	}
	if o.width == 0 {
		o.width = 80
	}
	rc = sessionsRun(o, &ob, &eb)
	if o.json {
		return ob.String(), eb.String(), rc
	}
	return stripFooter(ob.String()), eb.String(), rc
}

// stripFooter drops the last line, the counts (sessionsFooter), which
// TestSessions_Footer reads.
func stripFooter(out string) string {
	lines := strings.SplitAfter(out, "\n")
	if n := len(lines); n >= 2 && lines[n-1] == "" {
		return strings.Join(lines[:n-2], "")
	}
	return out
}

// Rows are newest first by last activity, one line each: id, status, age,
// the LAST request (not the first).
func TestSessions_RenderAndOrder(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t,
		map[string][]string{
			"20261101-000000": {"old question"},
			"20261125-115700": {"first ask", "the   latest\nask"},
		},
		map[string]time.Time{
			"20261101-000000": sessionsNow.Add(-72 * time.Hour),
			"20261125-115700": sessionsNow.Add(-3 * time.Minute),
		})
	out, errs, rc := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: sessionsDundDown})
	if rc != 0 {
		t.Fatalf("rc %d", rc)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines:\n%s", out)
	}
	if !strings.HasPrefix(lines[0], "20261125-115700") || !strings.HasPrefix(lines[1], "20261101-000000") {
		t.Errorf("not newest first:\n%s", out)
	}
	for _, want := range []string{"saved", "3m ago", "the latest ask"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("line %q lacks %q", lines[0], want)
		}
	}
	if strings.Contains(lines[0], "first ask") {
		t.Errorf("shows the first ask, not the last: %q", lines[0])
	}
	if !strings.Contains(lines[1], "3d ago") {
		t.Errorf("age of the old one: %q", lines[1])
	}
	if !strings.Contains(errs, "dund is not running") {
		t.Errorf("no dund-down note: %q", errs)
	}
}

// With dund up, its list says which sessions run; a dund session with no
// file here still shows, and another workspace's is left out without --all.
func TestSessions_DundStatus(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t,
		map[string][]string{"20261125-100000": {"a"}, "20261125-110000": {"b"}},
		map[string]time.Time{"20261125-100000": sessionsNow.Add(-2 * time.Hour), "20261125-110000": sessionsNow.Add(-time.Hour)})
	other := sessionsWorkspace(t, map[string][]string{"20261125-090000": {"elsewhere"}}, nil)
	live := func() ([]proto.SessionSummary, error) {
		return []proto.SessionSummary{
			{ID: "20261125-100000", Workspace: ws, Running: true, LastActive: sessionsNow.Add(-time.Minute).Format(time.RFC3339)},
			{ID: "20261125-110000", Workspace: ws},
			{ID: "20261125-090000", Workspace: other, Running: true},
		}, nil
	}
	out, errs, _ := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: live})
	if strings.Contains(out, "20261125-090000") {
		t.Errorf("other workspace listed without --all:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "20261125-100000") || !strings.Contains(lines[0], "running") {
		t.Errorf("running session first with its status:\n%s", out)
	}
	if !strings.Contains(lines[1], "saved") {
		t.Errorf("known, no engine: want saved:\n%s", out)
	}
	if errs != "" {
		t.Errorf("stderr with dund up: %q", errs)
	}
}

// --all lists every registered workspace and adds the directory, with ~.
func TestSessions_All(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	a := sessionsWorkspace(t, map[string][]string{"20261125-100000": {"in a"}}, nil)
	b := sessionsWorkspace(t, map[string][]string{"20261125-110000": {"in b"}}, nil)
	out, _, _ := runSessions(t, sessionsOpts{ws: a, all: true, n: 20, dund: sessionsDundDown, width: 400})
	for _, want := range []string{"in a", "in b"} {
		if !strings.Contains(out, want) {
			t.Errorf("--all lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "in a") > strings.Index(out, "in b") {
		t.Errorf("this workspace's session must come first:\n%s", out)
	}
	if got := sesslist.TildeDir(filepath.Join(home, "x", "y")); got != "~/x/y" {
		t.Errorf("tildeDir = %q", got)
	}
	_ = b
}

// -n cuts the rows and says how many are left; the request is cut to the
// terminal width.
func TestSessions_LimitAndTruncate(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ids := map[string][]string{}
	for _, id := range []string{"20261125-000001", "20261125-000002", "20261125-000003"} {
		ids[id] = []string{strings.Repeat("word ", 60)}
	}
	ws := sessionsWorkspace(t, ids, map[string]time.Time{
		"20261125-000001": sessionsNow.Add(-3 * time.Hour),
		"20261125-000002": sessionsNow.Add(-2 * time.Hour),
		"20261125-000003": sessionsNow.Add(-time.Hour),
	})
	out, _, _ := runSessions(t, sessionsOpts{ws: ws, n: 2, dund: sessionsDundDown, width: 60})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || lines[2] != "…1 more (-n 0 for all)" {
		t.Fatalf("want 2 rows and a more line:\n%s", out)
	}
	for _, l := range lines[:2] {
		if n := len([]rune(l)); n > 60 {
			t.Errorf("line is %d wide, want <= 60: %q", n, l)
		}
		if !strings.HasSuffix(l, "…") {
			t.Errorf("a cut request ends in …: %q", l)
		}
	}
}

// --json is one object with the rows; an empty workspace is an empty list.
func TestSessions_JSON(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t, map[string][]string{"20261125-100000": {"hi"}}, nil)
	out, _, rc := runSessions(t, sessionsOpts{ws: ws, n: 20, json: true, dund: sessionsDundDown})
	var got struct {
		Sessions []sesslist.Row `json:"sessions"`
		Total    int            `json:"total"`
		Dund     bool           `json:"dund"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || rc != 0 {
		t.Fatalf("rc %d, %v:\n%s", rc, err, out)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].Last != "hi" || got.Sessions[0].Status != "saved" || got.Dund {
		t.Errorf("got %+v", got)
	}
	empty := t.TempDir()
	out, _, _ = runSessions(t, sessionsOpts{ws: empty, n: 20, json: true, dund: sessionsDundDown})
	if !strings.Contains(out, `"sessions": []`) {
		t.Errorf("empty list should be []:\n%s", out)
	}
}

// A session file with no user message is not a session worth listing.
func TestSessions_SkipsNeverAsked(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t, map[string][]string{"20261125-100000": {"real"}, "20261125-110000": {}}, nil)
	out, _, _ := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: sessionsDundDown})
	if strings.Contains(out, "20261125-110000") || !strings.Contains(out, "real") {
		t.Errorf("never-asked session listed:\n%s", out)
	}
}

func TestSessions_Args(t *testing.T) {
	var out, errw bytes.Buffer
	if rc := sessionsCmd([]string{"--help"}, &out, &errw); rc != 0 || !strings.Contains(out.String(), "dun sessions") {
		t.Errorf("--help: rc %d", rc)
	}
	for _, bad := range [][]string{{"--bogus"}, {"-n"}, {"-n", "x"}, {"-n", "-1"}} {
		if rc := sessionsCmd(bad, &out, &errw); rc != 2 {
			t.Errorf("%v: rc %d, want 2", bad, rc)
		}
	}
}

func TestSessions_IsSubcommand(t *testing.T) {
	if !isSubcommand("sessions") {
		t.Error("sessions is not a subcommand")
	}
}

// A running session shows its engine's state, clients, pending prompts and
// last event; an editor waiting on prompts with the engine idle and quiet
// for 30s is SPINNING, in the line and in --json.
func TestSessions_LiveColumns(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t, map[string][]string{"20261125-100000": {"a"}, "20261125-110000": {"b"}}, map[string]time.Time{
		"20261125-100000": sessionsNow.Add(-2 * time.Hour), "20261125-110000": sessionsNow.Add(-time.Hour)})
	at := func(d time.Duration) string { return sessionsNow.Add(-d).UTC().Format(time.RFC3339) }
	live := func() ([]proto.SessionSummary, error) {
		return []proto.SessionSummary{
			{ID: "20261125-100000", Workspace: ws, Running: true, State: proto.SessionIdle, LastEvent: "turn_state", LastEventAt: at(time.Minute),
				Clients: []proto.ClientState{{Kind: proto.ClientACP, Name: "IntelliJ", Pending: 1, PendingSince: at(2 * time.Minute)}}},
			{ID: "20261125-110000", Workspace: ws, Running: true, State: proto.SessionBusy, LastEvent: "token", LastEventAt: at(time.Second),
				Clients: []proto.ClientState{{Kind: proto.ClientTUI}, {Kind: proto.ClientHeadless}}},
		}, nil
	}
	out, _, _ := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: live, width: 200})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines:\n%s", out)
	}
	for _, want := range []string{"running", "acp IntelliJ", "1 (2m)", "turn_state 1m", "SPINNING"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("spinning row lacks %q: %q", want, lines[1])
		}
	}
	for _, want := range []string{"busy", "tui, headless", "token 1s"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("busy row lacks %q: %q", want, lines[0])
		}
	}
	if strings.Contains(lines[0], "SPINNING") {
		t.Errorf("busy row flagged: %q", lines[0])
	}

	out, _, _ = runSessions(t, sessionsOpts{ws: ws, n: 20, dund: live, json: true})
	var got struct {
		Sessions []sesslist.Row `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	var spin sesslist.Row
	for _, r := range got.Sessions {
		if r.ID == "20261125-100000" {
			spin = r
		}
	}
	if !spin.Spinning || spin.Pending != 1 || spin.PendingSince != at(2*time.Minute) || spin.State != "idle" || spin.Status != "running" ||
		spin.LastEvent != "turn_state" || len(spin.Clients) != 1 || spin.Clients[0].Name != "IntelliJ" {
		t.Errorf("json row: %+v", spin)
	}
}

// A row shows when the model last answered (the newest entry with Usage)
// and the last file a write or edit named, relative to the workspace; a
// write of the plan file and a read are not edits; a session with neither
// shows "llm -" and "edit -" (USER 2026-12-07).
func TestSessions_LLMAndEdit(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t, map[string][]string{"20261125-115000": {"fix it"}, "20261125-114000": {"just asking"}}, nil)
	p := filepath.Join(harness.RootDir(ws), "20261125-115000.jsonl")
	at := sessionsNow.Add(-4 * time.Minute).UnixNano()
	var b strings.Builder
	for _, e := range []map[string]any{
		{"Kind": "tool_call", "ToolName": "write", "Content": `{"path":"` + filepath.Join(ws, "internal", "old.go") + `","content":"x"}`},
		{"Kind": "tool_call", "ToolName": "file_edit", "Content": `{"path":"` + filepath.Join(ws, "internal", "new.go") + `","old":"a","new":"b"}`, "Usage": map[string]any{"PromptTokens": 9}, "CreatedAt": at},
		{"Kind": "tool_call", "ToolName": "write", "Content": `{"path":"$DUN_PLAN","content":"steps"}`},
		{"Kind": "tool_call", "ToolName": "read", "Content": `{"path":"README.md"}`},
	} {
		j, _ := json.Marshal(e)
		b.Write(j)
		b.WriteString("\n")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(b.String())
	f.Close()
	out, _, _ := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: sessionsDundDown, width: 160})
	var edited, asked string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "20261125-115000"):
			edited = l
		case strings.HasPrefix(l, "20261125-114000"):
			asked = l
		}
	}
	for _, want := range []string{"llm 4m", "edit " + filepath.Join("internal", "new.go"), "fix it"} {
		if !strings.Contains(edited, want) {
			t.Errorf("row %q lacks %q", edited, want)
		}
	}
	for _, want := range []string{"llm -", "edit -"} {
		if !strings.Contains(asked, want) {
			t.Errorf("row %q lacks %q", asked, want)
		}
	}
	js, _, _ := runSessions(t, sessionsOpts{ws: ws, n: 20, dund: sessionsDundDown, json: true})
	if !strings.Contains(js, `"last_edit": "`+filepath.Join(ws, "internal", "new.go")+`"`) || !strings.Contains(js, `"last_llm": "`) {
		t.Errorf("json lacks last_llm/last_edit:\n%s", js)
	}
}

// The last line says how much runs, here and everywhere, with or without
// rows here (Carl 2026-12-17: "knowing HOW much is going on is hard").
func TestSessions_Footer(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := sessionsWorkspace(t, map[string][]string{"20261125-100000": {"a"}, "20261125-110000": {"b"}}, nil)
	other := sessionsWorkspace(t, map[string][]string{"20261125-090000": {"x"}, "20261125-080000": {"y"}, "20261125-070000": {"z"}}, nil)
	empty := t.TempDir()
	if _, err := project.Ensure(empty); err != nil {
		t.Fatal(err)
	}
	live := func() ([]proto.SessionSummary, error) {
		return []proto.SessionSummary{
			{ID: "20261125-100000", Workspace: ws, Running: true, State: proto.SessionIdle},
			{ID: "20261125-090000", Workspace: other, Running: true, State: proto.SessionBusy},
			{ID: "20261125-080000", Workspace: other, Running: true, State: proto.SessionIdle},
			{ID: "20261125-070000", Workspace: other},
			{ID: "20261125-090000-sub2", Workspace: other, Running: true, SpawnedBy: "20261125-090000", Agent: 2},
		}, nil
	}
	last := func(o sessionsOpts) string {
		var ob, eb bytes.Buffer
		o.now, o.width, o.n, o.dund = sessionsNow, 200, 20, live
		if rc := sessionsRun(o, &ob, &eb); rc != 0 {
			t.Fatalf("rc %d: %s", rc, eb.String())
		}
		lines := strings.Split(strings.TrimRight(ob.String(), "\n"), "\n")
		return lines[len(lines)-1]
	}
	want := "here: 2 (1 engine: 1 idle) · everywhere: 5 sessions, 3 engines running (1 busy, 2 idle) — dun sessions --all · dun sessions stop --idle"
	if got := last(sessionsOpts{ws: ws}); got != want {
		t.Errorf("footer\n got %q\nwant %q", got, want)
	}
	var ob, eb bytes.Buffer
	_ = sessionsRun(sessionsOpts{ws: empty, now: sessionsNow, width: 200, n: 20, dund: live}, &ob, &eb)
	if out := ob.String(); !strings.HasPrefix(out, "no sessions in this folder\nhere: 0 · everywhere: 5 sessions, 3 engines running") {
		t.Errorf("an empty folder:\n%s", out)
	}
	if got := last(sessionsOpts{ws: ws, all: true}); !strings.HasPrefix(got, "everywhere: 5 sessions, 3 engines running (1 busy, 2 idle) · ") {
		t.Errorf("--all footer %q", got)
	}
}
