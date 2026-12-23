package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A home with two sessions, A in ~/work and B in ~/other, and the
// files a machine keeps that are no session's.
func fakeHome(t *testing.T) string {
	h := t.TempDir()
	put(t, h, map[string]string{
		".dun/dund/sessions.json":                                    `[{"id":"20261218-090000","workspace":"` + h + `/work"},{"id":"20261218-100000","workspace":"` + h + `/other"}]`,
		".dun/dund/plan-asks.json":                                   `{"next":2,"asks":[{"id":"pa1","session":"20261218-090000"}],"decided":[{"id":"pa2","session":"20261218-100000"}]}`,
		".dun/projects.json":                                         `{"projects":{"` + h + `/work":"work-1","` + h + `/other":"other-2"},"homes":{"work-1":"` + h + `/work","other-2":"` + h + `/other"},"keys":{"git:aa":"work-1","git:bb":"other-2"}}`,
		".dun/config.json":                                           `{"url":"http://127.0.0.1:1/v1","key":"sk-secret"}`,
		".dun/dund/api-tokens.json":                                  `{"t":"20261218-090000"}`,
		".dun/dund/engines/1.json":                                   `{"session":"20261218-090000","token":"x"}`,
		".dun/sessions/work-1/20261218-090000.jsonl":                 `{"Kind":"user","Content":"hello from ` + h + `/work"}` + "\n",
		".dun/sessions/work-1/20261218-090000.sub1.jsonl":            `{"Kind":"user","Content":"Discuss one item with the person"}` + "\n",
		".dun/sessions/other-2/20261218-100000.jsonl":                `{"Kind":"user","Content":"private"}` + "\n",
		".dun/acp/dun-20261218-090000/plan.md":                       "# Plan: Friday\n",
		".dun/acp/dun-20261218-100000/plan.md":                       "# Plan: private\n",
		".config/dun-acp/logs/dun.managed/20261218-090000.jsonl":     `{"dunacpLog":1,"cwd":"` + h + `/work"}` + "\n",
		".config/dun-acp/logs/dun.managed/20261218-090000%2E1.jsonl": `{"dunacpLog":1}` + "\n",
		".config/dun-acp/logs/dun.managed/20261218-100000.jsonl":     `{"dunacpLog":1}` + "\n",
		".config/dun-acp/token":                                      "secret\n",
		".config/dun-acp/host.key":                                   "secret\n",
		".config/dun-acp/desks/Main.json":                            `{"wins":{"a":{"sessionId":"20261218-090000"}}}`,
		".config/dun-acp/projects.json":                              `{"projects":[{"path":"` + h + `/work"},{"path":"` + h + `/other"}]}`,
		".config/dun-acp/dund-origins.json":                          `{"20261218-090000":{"source":"dun-acp"},"20261218-100000":{"source":"dun-acp"}}`,
	})
	return h
}

func TestExport_TakesOneSessionAndNoSecret(t *testing.T) {
	h := fakeHome(t)
	out := t.TempDir()
	if err := runExport([]string{"-home", h, "-out", out, "-workspace", "work", "-rewrite", "hello=hi"}); err != nil {
		t.Fatal(err)
	}
	has := func(p string) bool { _, err := os.Stat(filepath.Join(out, "home", p)); return err == nil }
	for _, p := range []string{".dun/sessions/work-1/20261218-090000.jsonl", ".dun/sessions/work-1/20261218-090000.sub1.jsonl",
		".dun/acp/dun-20261218-090000/plan.md", ".config/dun-acp/logs/dun.managed/20261218-090000.jsonl",
		".config/dun-acp/logs/dun.managed/20261218-090000%2E1.jsonl", ".dun/dund/sessions.json", ".dun/dund/plan-asks.json",
		".dun/projects.json", ".config/dun-acp/projects.json", ".config/dun-acp/dund-origins.json"} {
		if !has(p) {
			t.Errorf("not taken: %s", p)
		}
	}
	for _, p := range []string{".dun/sessions/other-2/20261218-100000.jsonl", ".dun/acp/dun-20261218-100000/plan.md",
		".config/dun-acp/logs/dun.managed/20261218-100000.jsonl", ".dun/config.json", ".dun/dund/api-tokens.json",
		".dun/dund/engines/1.json", ".config/dun-acp/token", ".config/dun-acp/host.key", ".config/dun-acp/desks/Main.json"} {
		if has(p) {
			t.Errorf("taken: %s", p)
		}
	}
	err := filepath.Walk(filepath.Join(out, "home"), func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), h) || strings.Contains(string(b), "100000") || strings.Contains(string(b), "other") || strings.Contains(string(b), "pa2") {
			t.Errorf("%s names the home or the other session: %s", p, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(out, "home", ".dun/sessions/work-1/20261218-090000.jsonl"))
	if !strings.Contains(string(b), "hi from @HOME@/work") {
		t.Errorf("not rewritten: %s", b)
	}
}

func TestLoad_SeedsAndMerges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	a, b := t.TempDir(), t.TempDir()
	put(t, a, map[string]string{
		"fixture.json":                  `{"repos":[{"dir":"work","commits":[{"author":"Ana","date":"2026-12-18T09:40:00","message":"first","files":{"README.md":"in @HOME@/work\n"}}],"worktree":{"notes.md":"draft\n"}}],"projects":["work"],"sessions":["s1"]}`,
		"home/.dun/dund/sessions.json":  `[{"id":"s1","workspace":"@HOME@/work"}]`,
		"home/.dun/dund/plan-asks.json": `{"next":1,"asks":[{"id":"pa1"}]}`,
		"home/.dun/sessions/w/s1.jsonl": "{}\n",
	})
	put(t, b, map[string]string{
		"fixture.json":                  `{"repos":[{"dir":"site","commits":[{"author":"Sam","date":"2026-12-18T10:00:00","message":"site","files":{"index.html":"<p>hi</p>\n"}}]}],"sessions":["s2"]}`,
		"home/.dun/dund/sessions.json":  `[{"id":"s2","workspace":"@HOME@/site"}]`,
		"home/.dun/dund/plan-asks.json": `{"next":3,"decided":[{"id":"pa2"}]}`,
	})
	h := t.TempDir()
	posts := filepath.Join(t.TempDir(), "posts.json")
	if err := runLoad([]string{"-home", h, "-posts-out", posts, a, b}); err != nil {
		t.Fatal(err)
	}
	if s, _ := os.ReadFile(filepath.Join(h, "work/README.md")); string(s) != "in "+h+"/work\n" {
		t.Errorf("README: %q", s)
	}
	if s, _ := os.ReadFile(filepath.Join(h, "work/notes.md")); string(s) != "draft\n" {
		t.Errorf("the worktree: %q", s)
	}
	if out, err := exec.Command("git", "-C", filepath.Join(h, "work"), "log", "--format=%an %ad %s", "--date=format:%H:%M").Output(); err != nil || strings.TrimSpace(string(out)) != "Ana 09:40 first" {
		t.Errorf("history: %q %v", out, err)
	}
	var reg []map[string]string
	s, _ := os.ReadFile(filepath.Join(h, ".dun/dund/sessions.json"))
	if json.Unmarshal(s, &reg) != nil || len(reg) != 2 || reg[0]["workspace"] != h+"/work" {
		t.Errorf("the registries merged: %s", s)
	}
	var pa struct {
		Next    float64 `json:"next"`
		Asks    []any   `json:"asks"`
		Decided []any   `json:"decided"`
	}
	s, _ = os.ReadFile(filepath.Join(h, ".dun/dund/plan-asks.json"))
	if json.Unmarshal(s, &pa) != nil || pa.Next != 3 || len(pa.Asks) != 1 || len(pa.Decided) != 1 {
		t.Errorf("the asks merged: %s", s)
	}
	if s, _ := os.ReadFile(posts); !strings.Contains(string(s), h+"/work") {
		t.Errorf("posts: %s", s)
	}
	// Two fixtures with one ask id: refused.
	c := t.TempDir()
	put(t, c, map[string]string{"fixture.json": `{}`, "home/.dun/dund/plan-asks.json": `{"asks":[{"id":"pa1"}]}`})
	if err := runLoad([]string{"-home", t.TempDir(), a, c}); err == nil || !strings.Contains(err.Error(), "pa1") {
		t.Errorf("an ask twice: %v", err)
	}
}

func TestCheck_ReplyProposalFile(t *testing.T) {
	h := t.TempDir()
	put(t, h, map[string]string{
		".dun/projects.json":           `{"homes":{"site-1":"` + h + `/site"}}`,
		".dun/sessions/site-1/a.jsonl": `{"Kind":"user","Content":"Discuss one item with the person: x"}` + "\n" + `{"Kind":"user","Content":"Who wrote it?"}` + "\n" + `{"Kind":"assistant","Content":"Ana."}` + "\n",
		".dun/sessions/site-1/b.jsonl": `{"Kind":"user","Content":"hello there"}` + "\n" + `{"Kind":"assistant","Content":"Hi."}` + "\n",
		".dun/dund/plan-asks.json":     `{"decided":[{"id":"pa1","status":"approved","use":"the post for #team"}]}`,
		"site/README.md":               "Launch on Monday\n",
	})
	ok := func(args ...string) {
		t.Helper()
		if _, err := runCheck(args, h); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	fail := func(args ...string) {
		t.Helper()
		if line, err := runCheck(args, h); err == nil {
			t.Errorf("%v passed: %s", args, line)
		}
	}
	ok("reply", "who wrote", "-discussion", "-in", "site")
	ok("reply", "hello there")
	fail("reply", "nobody said this")
	fail("reply", "who wrote", "-in", "work")
	ok("reply", "who wrote", "-about", "x")
	fail("reply", "who wrote", "-about", "friday-summary.md")
	ok("reply", "who wrote", "-with", "Discuss one item") // the same chat
	fail("reply", "who wrote", "-with", "hello there")    // asked in another chat
	ok("reply", "hello there", "-with", "!who wrote")     // a chat of its own
	fail("reply", "who wrote", "-with", "!discuss one")
	if _, err := runCheck([]string{"reply", "hello there", "-discussion"}, h); err == nil || !strings.Contains(err.Error(), "the main chat") {
		t.Errorf("asked in the main chat, not a discussion: %v", err)
	}
	ok("proposal", "approved", "#team")
	fail("proposal", "rejected")
	ok("file", "site/README.md", "monday")
	fail("file", "site/README.md", "friday")
}

// The sessions' dun is "this machine's": its version is a mark in the
// fixture, the loading machine's on load, so no session asks to be
// continued on another dun.
func TestLoad_PutsTheMachinesDunVersion(t *testing.T) {
	a := t.TempDir()
	put(t, a, map[string]string{
		"fixture.json": `{}`,
		"home/.config/dun-acp/logs/dun.managed/s1.jsonl": `{"agent":{"version":"@DUN_VERSION@","path":"@HOME@/.local/share/dun-acp/agents/dun/@DUN_VERSION@/dun","label":"dun @DUN_VERSION_SHORT@ · managed"}}` + "\n",
	})
	h := t.TempDir()
	if err := runLoad([]string{"-home", h, "-dun-version", "v0.27.0-rc.1-12-gabcdef0-dirty", a}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(h, ".config/dun-acp/logs/dun.managed/s1.jsonl"))
	want := `{"agent":{"version":"v0.27.0-rc.1-12-gabcdef0-dirty","path":"` + h + `/.local/share/dun-acp/agents/dun/v0.27.0-rc.1-12-gabcdef0-dirty/dun","label":"dun v0.27.0-rc.1-12 · managed"}}` + "\n"
	if string(b) != want {
		t.Errorf("loaded:\n%s\nwant:\n%s", b, want)
	}
	if got := shortVersion("v0.26.0-rc.2-358-g6ee564a2"); got != "v0.26.0-rc.2-358" {
		t.Errorf("short: %q", got)
	}
}
