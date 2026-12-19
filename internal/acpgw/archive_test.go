package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/testwait"
)

func markedRow(s *Server, sid string) *loggedSession {
	rows, _ := s.loggedSessions()
	s.markRows(rows)
	for i := range rows {
		if rows[i].SessionID == sid {
			return &rows[i]
		}
	}
	return nil
}

func gwHolds(s *Server, sid string) bool {
	a := s.agents["fake"]
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[sid] != nil
}

// archive asks the gateway to archive sid; its answer.
func (d *desk) archive(params map[string]any) got {
	d.t.Helper()
	id := d.request(methodArchive, params)
	g, _ := d.until("the archive's answer", isResponse(id))
	return g
}

// Archive: a reason is required; the loop stops, the session is let go
// (its desks told), its log stays, /sessions and archive.json have the
// archive. A session/load brings it back and clears it; so does unarchive.
func TestArchiveAndUnarchive(t *testing.T) {
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m"})
	if s.loops.info("fake", sid) == nil {
		t.Fatal("no loop to stop")
	}

	if g := d.archive(map[string]any{"sessionId": sid, "reason": "finished"}); g.Error == nil {
		t.Fatalf("an unknown reason: %s", g.Result)
	}
	id := d.request(methodArchive, map[string]any{"sessionId": sid, "reason": "Done", "note": "  shipped \n it "})
	mark, _ := d.until("the archive's mark", isMethod(noteMark))
	if !strings.Contains(string(mark.Params), `"reason":"done"`) {
		t.Fatalf("the mark: %s", mark.Params)
	}
	g, _ := d.until("the archive's answer", isResponse(id))
	var ans archiveAnswer
	if json.Unmarshal(g.Result, &ans); ans.Archived.Reason != "done" || ans.Archived.Note != "shipped it" || ans.Archived.At.IsZero() {
		t.Fatalf("the answer: %s %s", g.Result, g.Error)
	}
	if gwHolds(s, sid) {
		t.Fatal("the gateway still holds an archived session")
	}
	if s.loops.info("fake", sid) != nil {
		t.Fatal("the loop survived the archive")
	}
	if _, err := os.Stat(filepath.Join(s.Home, "logs", "fake", logFileName(sid))); err != nil {
		t.Fatalf("the log went: %v", err)
	}
	r := markedRow(s, sid)
	if r == nil || r.Archived == nil || r.Archived.Reason != "done" || r.Live {
		t.Fatalf("the row: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Home, "archive.json")); !strings.Contains(string(b), `"fake:`+sid+`"`) {
		t.Fatalf("archive.json: %s", b)
	}

	// Opening it again (session/load) resumes it and clears the archive.
	if g, _ := d.load(sid, cwd); g.Error != nil {
		t.Fatalf("session/load: %s", g.Error)
	}
	if r := markedRow(s, sid); r == nil || r.Archived != nil || !r.Live {
		t.Fatalf("the row after the load: %+v", r)
	}
	d.promptAll(sid, "hello again")

	// Unarchive, the method.
	d.archive(map[string]any{"sessionId": sid, "reason": "blocked"})
	id = d.request(methodUnarchive, map[string]any{"sessionId": sid})
	if g, _ := d.until("unarchive's answer", isResponse(id)); !strings.Contains(string(g.Result), `"unarchived":true`) {
		t.Fatalf("unarchive: %s %s", g.Result, g.Error)
	}
	if r := markedRow(s, sid); r == nil || r.Archived != nil {
		t.Fatalf("the row after unarchive: %+v", r)
	}
}

// Delete: the gateway's log, title, loop, archive and favorite go; the
// session ends; another host's favorite of the same id stays.
func TestDeleteSession(t *testing.T) {
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	gwTool(s, sid, "dun_rename", map[string]any{"title": "Doomed"})
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m"})
	d.archive(map[string]any{"sessionId": sid, "reason": "abandoned"})
	other := d.newSessionIn(cwd)
	d.promptAll(other, "hello")
	favs, _ := json.Marshal(favoritesFile{Favorites: []Favorite{{Host: s.Name, Agent: "fake", SessionID: sid}, {Host: "elsewhere", Agent: "fake", SessionID: sid}, {Host: s.Name, Agent: "fake", SessionID: other}}})
	if err := os.WriteFile(s.favoritesPath(), favs, 0o600); err != nil {
		t.Fatal(err)
	}

	id := d.request(methodDelete, map[string]any{"sessionId": sid})
	if g, _ := d.until("delete's answer", isResponse(id)); !strings.Contains(string(g.Result), `"deleted":true`) {
		t.Fatalf("delete: %s %s", g.Result, g.Error)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "logs", "fake", logFileName(sid))); !os.IsNotExist(err) {
		t.Fatalf("the log is still there: %v", err)
	}
	if markedRow(s, sid) != nil {
		t.Fatal("/sessions still lists it")
	}
	if _, ok := s.titles.get("fake", sid); ok {
		t.Fatal("titles.json kept it")
	}
	if s.loops.info("fake", sid) != nil || s.marks.archived("fake", sid) != nil {
		t.Fatal("its loop or archive survived")
	}
	if got := s.readFavorites(); len(got) != 2 || got[0].Host != "elsewhere" || got[1].SessionID != other {
		t.Fatalf("favorites after the delete: %+v", got)
	}
	if markedRow(s, other) == nil {
		t.Fatal("the other session went too")
	}

	// A held one ends too.
	id = d.request(methodDelete, map[string]any{"sessionId": other})
	d.until("delete's answer", isResponse(id))
	if gwHolds(s, other) || markedRow(s, other) != nil {
		t.Fatal("a held session survived its delete")
	}
}

// The review's instructions: the nearest folder up wins; in a folder,
// .dun/session-review.md before AGENTS.md's "Session review" section,
// before CLAUDE.md's; the default with none.
func TestReviewInstructionsLookup(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(filepath.Join(sub, ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what, want, wantFile string) {
		t.Helper()
		got, f := reviewInstructions(sub)
		if got != want || f != wantFile {
			t.Fatalf("%s: %q from %q, want %q from %q", what, got, f, want, wantFile)
		}
	}
	check("none", defaultReviewTemplate, "")

	write(filepath.Join(root, "CLAUDE.md"), "# P\n\n## Session review\n\nfrom claude\n\n## Other\n\nnot this\n")
	check("CLAUDE.md up", "from claude", filepath.Join(root, "CLAUDE.md"))

	write(filepath.Join(root, "AGENTS.md"), "# P\n\n```\n## Session review\nfenced\n```\n\n## Session Review\n\nfrom agents\n\n### Its part\n\nkept\n\n## Next\n")
	check("AGENTS.md before CLAUDE.md", "from agents\n\n### Its part\n\nkept", filepath.Join(root, "AGENTS.md"))

	write(filepath.Join(root, ".dun-unused"), "")
	if err := os.MkdirAll(filepath.Join(root, ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, ".dun", "session-review.md"), "from the root's file\n")
	check("the file before the sections", "from the root's file", filepath.Join(root, ".dun", "session-review.md"))

	write(filepath.Join(sub, "AGENTS.md"), "## Session review\nnearest\n")
	check("the nearest folder", "nearest", filepath.Join(sub, "AGENTS.md"))

	write(filepath.Join(sub, ".dun", "session-review.md"), "   \n")
	check("an empty file does not count", "nearest", filepath.Join(sub, "AGENTS.md"))
}

// The review log: the nearest one up, else the git checkout's top, else
// the folder.
func TestReviewLogPath(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "x", "y")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := reviewLogPath(sub); got != filepath.Join(sub, reviewLog) {
		t.Fatalf("no checkout: %s", got)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := reviewLogPath(sub); got != filepath.Join(root, reviewLog) {
		t.Fatalf("the checkout's top: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(sub, "..", ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	near := filepath.Join(root, "x", reviewLog)
	if err := os.WriteFile(near, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := reviewLogPath(sub); got != near {
		t.Fatalf("the nearest log: %s", got)
	}
}

// Close with review: a new session of the same agent in the same folder,
// titled "Review: <name>", marked as the review (archive.json, /sessions,
// its desks), never nudged for a name; its first prompt is the project's
// instructions, the transcript's path and size (not the transcript), and
// the review log's path and last lines.
func TestReviewStart(t *testing.T) {
	nudgeOn(t, 10*time.Millisecond)
	s, hs := mcpServer(t, nil)
	s.reviewConf = func() dunconfig.DunConfig { // the window, kept behind the setting
		return dunconfig.DunConfig{SessionReview: &dunconfig.SessionReview{Window: true}}
	}
	s.SetSelfURL(hs.URL)
	root := t.TempDir()
	cwd := filepath.Join(root, "svc")
	if err := os.MkdirAll(filepath.Join(root, ".dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("## Session review\n\nLook for migrations.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("2026-12-%02d | kind %d | sufficient | none", i%28+1, i))
	}
	if err := os.WriteFile(filepath.Join(root, reviewLog), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "make the users migration")
	gwTool(s, sid, "dun_rename", map[string]any{"title": "Users migration"})

	g := d.archive(map[string]any{"sessionId": sid, "reason": "done", "review": true})
	var ans archiveAnswer
	_ = json.Unmarshal(g.Result, &ans)
	if ans.Review == nil || ans.Review.Title != "Review: Users migration" || ans.ReviewError != "" {
		t.Fatalf("the answer: %s %s", g.Result, g.Error)
	}
	rsid := ans.Review.SessionID
	if ans.Archived.Review != rsid || s.marks.archived("fake", sid).Review != rsid {
		t.Fatalf("the archive does not name its review: %+v", ans.Archived)
	}
	if s.marks.reviewOf("fake", rsid) != sid {
		t.Fatal("archive.json does not mark the review")
	}

	// Its first prompt, once its turn ended.
	text := func() string {
		var b strings.Builder
		for _, m := range sessionLog(s, "fake", rsid) {
			if m.method() == "session/update" && strings.Contains(string(m["params"]), "user_message_chunk") {
				var p struct {
					Update struct {
						Content struct {
							Text string `json:"text"`
						} `json:"content"`
					} `json:"update"`
				}
				_ = json.Unmarshal(m["params"], &p)
				b.WriteString(p.Update.Content.Text + "\n")
			}
		}
		return b.String()
	}
	testwait.Until(t, "the review's prompt", 5*time.Second, func() bool { return strings.Contains(text(), "review log") })
	p := text()
	if !strings.Contains(p, "Look for migrations.") || strings.Contains(p, "Identify:") {
		t.Fatalf("not the project's instructions:\n%s", p)
	}
	if strings.Contains(p, "make the users migration") {
		t.Fatalf("the transcript was pasted into the prompt:\n%s", p)
	}
	m := regexp.MustCompile(`lines\): (\S+\.md)`).FindStringSubmatch(p)
	if m == nil {
		t.Fatalf("no transcript path:\n%s", p)
	}
	if b, err := os.ReadFile(m[1]); err != nil || !strings.Contains(string(b), "User: make the users migration") {
		t.Fatalf("the transcript %s: %q %v", m[1], b, err)
	}
	if !strings.Contains(p, filepath.Join(root, reviewLog)) || !strings.Contains(p, "kind 60 |") || strings.Contains(p, "kind 10 |") {
		t.Fatalf("the review log's tail:\n%s", p)
	}
	if !strings.Contains(p, logFileName(sid)) {
		t.Fatalf("no raw log path:\n%s", p)
	}
	if countMarked(sessionLog(s, "fake", rsid), metaInstructions) != 1 {
		t.Fatal("the instructions are not marked as instructions")
	}

	// Its row and its mark; no nudge.
	r := markedRow(s, rsid)
	if r == nil || r.Title != "Review: Users migration" || r.ReviewOf != sid || r.Cwd != cwd {
		t.Fatalf("the review's row: %+v", r)
	}
	found := false
	for _, x := range sessionLog(s, "fake", rsid) {
		found = found || (x.method() == noteMark && strings.Contains(string(x["params"]), `"reviewOf":"`+sid+`"`))
	}
	if !found {
		t.Fatal("no review mark in its log")
	}
	testwait.Never(t, "a rename nudge of the review", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", rsid), metaNudge) > 0 })

	// Default instructions, and an empty review log, elsewhere.
	other := t.TempDir()
	sid2 := d.newSessionIn(other)
	d.promptAll(sid2, "hello")
	g = d.archive(map[string]any{"sessionId": sid2, "reason": "abandoned", "review": true})
	_ = json.Unmarshal(g.Result, &ans)
	if ans.Review == nil || ans.Review.Title != "Review: "+filepath.Base(other) {
		t.Fatalf("the second review: %s", g.Result)
	}
	testwait.Until(t, "the default prompt", 5*time.Second, func() bool {
		var all strings.Builder
		for _, x := range sessionLog(s, "fake", ans.Review.SessionID) {
			all.Write(x["params"])
		}
		return strings.Contains(all.String(), "Identify:") && strings.Contains(all.String(), "first review")
	})
}
