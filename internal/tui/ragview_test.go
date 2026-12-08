package tui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/proto"
)

func ragEvent(msg string) evMsg {
	rep := proto.RagProjects{Current: "dun", Open: 1, MaxOpen: 4, IdleMin: 10, BudgetPct: 25, RSSMB: 410, BudgetMB: 3900,
		EveryMin: 60, AutoMaxMB: 1024, CapsFile: "/h/mcp.json", Keep: 30, Message: msg,
		Stages: []proto.RagStage{{Name: "embed", On: true, Model: "local-nomic-embed-text", Key: "facets.embed"},
			{Name: "segment", Effect: "rule-based", Key: "facets.segment"}, {Name: "identity", Effect: "no summaries", Key: "facets.identity"},
			{Name: "vision", Stand: "tesseract", Key: "facets.vision"}}, StagesFile: "/h/config.json",
		SourcesGlobal: map[string]bool{"sessions": false}, Boosts: []string{"file read ×1.3"},
		Rows: []proto.RagProjectRow{
			{Project: "dun", Root: "/w/dun", Pinned: true, State: "open", Files: 3120, Bytes: 48 << 20, LastIndex: time.Now().Add(-2 * time.Minute).Unix(),
				Sources: []proto.RagSourceRow{{Name: "code", On: true, Scope: "default", Bytes: 40 << 20}, {Name: "docs", On: false, Scope: "project", Bytes: 3 << 20},
					{Name: "sessions", On: false, Scope: "global"}, {Name: "memory", On: true, Scope: "default"}}},
			{Project: "aw4", Root: "/w/aw4", State: "closed", Files: -1, Bytes: 7 << 20,
				Sources: []proto.RagSourceRow{{Name: "code", On: true}, {Name: "docs", On: true}, {Name: "sessions", On: false, Scope: "global"}, {Name: "memory", On: true}}},
			{Project: "ghost", State: "closed", Files: -1},
		}}
	b, _ := json.Marshal(rep)
	var ev evMsg
	_ = json.Unmarshal(b, &ev)
	ev["type"] = "rag_projects"
	return ev
}

func openedRag(t *testing.T, width int) (*tuiModel, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	m = nm.(tuiModel)
	m.openRagProjects()
	var sent map[string]string
	_ = json.Unmarshal(buf.Bytes(), &sent)
	if sent["id"] != "ragprojects" || sent["action"] != "view" {
		t.Fatalf("asked the engine for %q", buf.String())
	}
	m = m.feed(ragEvent(""))
	if m.ragPaging() == nil {
		t.Fatal("the table did not open")
	}
	return &m, &buf
}

// The panel shows every project with its columns, this session's first, the
// caps read-only with where they are set, and what each key does.
func TestRagView_Panel(t *testing.T) {
	m, _ := openedRag(t, 120)
	v := m.ragPaging()
	head := stripANSI(strings.Join(v.lines(m, 120), "\n"))
	for _, want := range []string{"/rag projects", "1 of 4 sets open", "caps, read-only — set in /h/mcp.json", "max_open 4", "kept 30 days", "search boost: file read ×1.3"} {
		if !strings.Contains(head, want) {
			t.Errorf("status pane lacks %q:\n%s", want, head)
		}
	}
	rows := stripANSI(m.pg.view(120, 10))
	for _, want := range []string{"project  pin", "dun", "pinned", "open", "3,120", "48 MB", "aw4", "closed", "never", "← this session"} {
		if !strings.Contains(rows, want) {
			t.Errorf("table lacks %q:\n%s", want, rows)
		}
	}
	eff := stripANSI(strings.Join(v.effects(v.row(0), 120), "\n"))
	for _, want := range []string{"enter  index dun now: scans its files", "unpin: dund stops indexing it on a schedule", "30 → 60 days for every project", "saved in /h/mcp.json"} {
		if !strings.Contains(eff, want) {
			t.Errorf("effects lack %q:\n%s", want, eff)
		}
	}
}

// Each key sends the command a person could type, with the effect in the
// control's own words; a project with no known directory sends nothing for
// pin or index.
func TestRagView_Keys(t *testing.T) {
	m, buf := openedRag(t, 120)
	send := func(k string) string {
		t.Helper()
		buf.Reset()
		var cur tea.Model = *m
		cur, _ = cur.Update(runesKey([]rune(k)))
		*m = cur.(tuiModel)
		var got map[string]string
		_ = json.Unmarshal(buf.Bytes(), &got)
		return got["id"] + " " + got["action"]
	}
	for _, c := range []struct{ key, want string }{
		{"p", "ragprojects view unpin dun"},
		{"d", "ragprojects view keep 60 --global"},
		{"D", "ragprojects view keep 60 --project dun"},
		{"r", "ragprojects view"},
		{"j", " "},
		{"p", "ragprojects view pin aw4"},
	} {
		if got := send(c.key); got != c.want {
			t.Errorf("%s sent %q, want %q", c.key, got, c.want)
		}
	}
	buf.Reset()
	var cur tea.Model = *m
	cur, _ = cur.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	*m = cur.(tuiModel)
	var got map[string]string
	_ = json.Unmarshal(buf.Bytes(), &got)
	if !strings.Contains(got["action"], "index aw4") {
		t.Errorf("enter sent %q", buf.String())
	}
	if v := m.ragPaging(); !strings.Contains(stripANSI(strings.Join(v.effects(v.row(2), 120), "\n")), "no directory is known") {
		t.Error("a project with no directory must say why it cannot be pinned")
	}
}

// A fresh table keeps the selection on its project and flashes the outcome.
func TestRagView_RefreshKeepsSelection(t *testing.T) {
	m, _ := openedRag(t, 120)
	m.pg.cur = 1
	*m = m.feed(ragEvent("pinned aw4: dund indexes it at its start"))
	if r := m.ragPaging().row(m.pg.cur); r == nil || r.Project != "aw4" {
		t.Fatalf("selection moved: %+v", r)
	}
	if !strings.Contains(m.flashText, "pinned aw4") {
		t.Errorf("outcome not shown: %q", m.flashText)
	}
}

// On a phone a row is two lines and the sources/boost lines are dropped.
func TestRagView_Narrow(t *testing.T) {
	m, _ := openedRag(t, 60)
	rows := stripANSI(m.pg.view(60, 12))
	if !strings.Contains(rows, "3,120 files · 48 MB") || strings.Contains(rows, "project  pin") {
		t.Errorf("narrow rows:\n%s", rows)
	}
}

// An empty set of projects and a dund that does not answer are designed.
func TestRagView_EmptyAndDown(t *testing.T) {
	var buf bytes.Buffer
	m := newTUIModel(&dunProc{stdin: bufCloser{&buf}}, "/ws")
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = nm.(tuiModel)
	m.openRagProjects()
	m = m.feed(evMsg{"type": "rag_projects", "down": true, "note": "dund did not answer (EOF): start it with `dun dund service restart`", "rows": []any{}})
	v := m.ragPaging()
	if v == nil || !strings.Contains(stripANSI(strings.Join(v.lines(&m, 100), "\n")), "dund is not answering") ||
		!strings.Contains(stripANSI(m.pg.view(100, 8)), "no project indexed yet") {
		t.Fatalf("down/empty:\n%s", stripANSI(m.pg.view(100, 8)))
	}
}

// The status pane shows each model stage with its state and model, and a
// line with the key for every stage that is off.
func TestRagView_Stages(t *testing.T) {
	m, _ := openedRag(t, 140)
	head := stripANSI(strings.Join(m.ragPaging().lines(m, 140), "\n"))
	for _, want := range []string{"embed: local-nomic-embed-text · segment: off (rule-based) · identity: off (no summaries) · vision: tesseract",
		"segment off:", "set facets.segment in /h/config.json", "set facets.identity in /h/config.json"} {
		if !strings.Contains(head, want) {
			t.Errorf("status pane lacks %q:\n%s", want, head)
		}
	}
}

// Sources are editable: 1-4 flip one for the project (back to unset when that
// is what every project has), ! @ # $ for every project, x drops what is off;
// the pane states each effect, with the size an off source keeps.
func TestRagView_Sources(t *testing.T) {
	m, buf := openedRag(t, 140)
	v := m.ragPaging()
	rows := stripANSI(m.pg.view(140, 10))
	if !strings.Contains(rows, "off: docs 3 MB, sessions") {
		t.Errorf("a row names its off sources:\n%s", rows)
	}
	eff := stripANSI(strings.Join(v.effects(v.row(0), 140), "\n"))
	for _, want := range []string{"code on · docs off (3 MB kept) · sessions off · memory on", "index stays on disk",
		"DUN_MEMORY=0", "! @ # $", "sessions off", "x  drop docs (3 MB)", "from scratch"} {
		if !strings.Contains(eff, want) {
			t.Errorf("effects lack %q:\n%s", want, eff)
		}
	}
	send := func(k string) string {
		t.Helper()
		buf.Reset()
		var cur tea.Model = *m
		cur, _ = cur.Update(runesKey([]rune(k)))
		*m = cur.(tuiModel)
		var got map[string]string
		_ = json.Unmarshal(buf.Bytes(), &got)
		return got["action"]
	}
	for _, c := range []struct{ key, want string }{
		{"1", "view source code off --project dun"},
		{"2", "view source docs unset --project dun"},  // on again is what every project has,
		{"3", "view source sessions on --project dun"}, // global is off: on is the override
		{"!", "view source code off --global"},
		{"#", "view source sessions unset --global"}, // global off → unset turns it back on
		{"x", "view drop dun"},
	} {
		if got := send(c.key); got != c.want {
			t.Errorf("%s sent %q, want %q", c.key, got, c.want)
		}
	}
	send("j") // aw4 has nothing droppable on disk
	if got := send("x"); got != "" {
		t.Errorf("x with nothing to drop sent %q", got)
	}
	m.pg.cur = 2 // ghost: no directory
	if got := send("1"); got != "" {
		t.Errorf("a source key on a project with no directory sent %q", got)
	}
}
