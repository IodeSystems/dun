package fileperm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The TUI's allow question is unchanged by ACP's two-way permission.
func TestAllowOptions_Unchanged(t *testing.T) {
	opts, rec := AllowOptions()
	if !slices.Equal(opts, []string{"yes, session", "yes, project", "yes, global", "no"}) || !slices.Equal(rec, []string{"yes, session"}) {
		t.Fatalf("%q %q", opts, rec)
	}
}

func TestCutScope(t *testing.T) {
	for _, c := range []struct{ in, rest, scope string }{
		{"/a/b — scope: project", "/a/b", ScopeProject},
		{"git root: /r/ — scope: session", "git root: /r/", ScopeSession},
		{WithScope("just this file: /f", ScopeGlobal), "just this file: /f", ScopeGlobal},
		{"/a/b", "/a/b", ""},
		{"/a/b — scope: galaxy", "/a/b — scope: galaxy", ""},
	} {
		if r, s := CutScope(c.in); r != c.rest || s != c.scope {
			t.Errorf("CutScope(%q) = %q, %q", c.in, r, s)
		}
	}
}

func TestIsFollowup(t *testing.T) {
	ch, _ := Expand(t.TempDir(), true, "")
	labels := func(cs []Choice) (out []string) {
		for _, c := range cs {
			out = append(out, c.Label)
		}
		return out
	}
	if !IsFollowup(labels(ch)) || !IsFollowup(labels(WriteChoices("/d/f", "/d"))) {
		t.Error("expand or write choices not a follow-up")
	}
	if allow, _ := AllowOptions(); IsFollowup(allow) || IsFollowup([]string{"x", "y"}) || IsFollowup(nil) {
		t.Error("a follow-up")
	}
}

// IsAllow tells the allow question (a permission) from any other.
func TestIsAllow(t *testing.T) {
	opts, _ := AllowOptions()
	if !IsAllow(opts) || IsAllow([]string{AllowSession, Deny}) || IsAllow(nil) {
		t.Fatal("IsAllow")
	}
}

func mkdirs(t *testing.T, ps ...string) {
	t.Helper()
	for _, p := range ps {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func touch(t *testing.T, p string) {
	t.Helper()
	mkdirs(t, filepath.Dir(p))
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// tmp is a real (symlink-resolved) temp dir: macOS's /var is a link.
func tmp(t *testing.T) string {
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCovers(t *testing.T) {
	for _, c := range []struct {
		grant string
		dir   bool
		p     string
		want  bool
	}{
		{"/a/b/f.go", false, "/a/b/f.go", true},
		{"/a/b/f.go", false, "/a/b/g.go", false}, // sibling of a file grant
		{"/a/b", true, "/a/b/g.go", true},        // sibling under its directory
		{"/a/b", true, "/a/b/c/d/e.go", true},
		{"/a/b", true, "/a/b", true},
		{"/a/b", true, "/a/bc/f.go", false}, // prefix, not a descendant
		{"/a/b", true, "/a/bc", false},
		{"/a/b", true, "/a", false},
		{"/a/b/", true, "/a/b/f", true},
		{"/a/b", false, "/a/b/f", false}, // a file grant has no descendants
	} {
		if got := Covers(c.grant, c.dir, c.p); got != c.want {
			t.Errorf("Covers(%q, %v, %q) = %v, want %v", c.grant, c.dir, c.p, got, c.want)
		}
	}
}

func labels(cs []Choice) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Label)
	}
	return out
}

func TestExpand(t *testing.T) {
	d := tmp(t)
	home := filepath.Join(d, "home")
	repo := filepath.Join(d, "repo")
	mkdirs(t, filepath.Join(repo, ".git"), filepath.Join(d, "plain"))
	touch(t, filepath.Join(repo, "sub", "f.go"))
	touch(t, filepath.Join(repo, "top.go"))
	touch(t, filepath.Join(d, "plain", "n.txt"))
	touch(t, filepath.Join(home, "dot", "x"))
	touch(t, filepath.Join(home, ".bashrc"))
	mkdirs(t, filepath.Join(home, ".git"))
	for _, c := range []struct {
		name   string
		target string
		dir    bool
		want   []string
		rec    int
	}{
		{"file in a repo subdir", filepath.Join(repo, "sub", "f.go"), false,
			[]string{"just this file: " + repo + "/sub/f.go", "parent directory: " + repo + "/sub/", "git root: " + repo + "/"}, 0},
		{"git root equals the directory", filepath.Join(repo, "top.go"), false,
			[]string{"just this file: " + repo + "/top.go", "parent directory: " + repo + "/"}, 0},
		{"no repository", filepath.Join(d, "plain", "n.txt"), false,
			[]string{"just this file: " + d + "/plain/n.txt", "parent directory: " + d + "/plain/"}, 0},
		{"a new file in a missing directory", filepath.Join(d, "plain", "new", "n.txt"), false,
			[]string{"just this file: " + d + "/plain/new/n.txt"}, 0},
		{"home is a repository: no git root", filepath.Join(home, "dot", "x"), false,
			[]string{"just this file: " + home + "/dot/x", "parent directory: " + home + "/dot/"}, 0},
		{"a file in home: not home itself", filepath.Join(home, ".bashrc"), false,
			[]string{"just this file: " + home + "/.bashrc"}, 0},
		{"a directory in a repo", filepath.Join(repo, "sub"), true,
			[]string{"just this directory: " + repo + "/sub/", "git root: " + repo + "/"}, 0},
		{"the git root itself", repo, true, []string{"just this directory: " + repo + "/"}, 0},
		{"a file in /", "/f", false, []string{"just this file: /f"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, rec := Expand(c.target, c.dir, home)
			if got := labels(cs); strings.Join(got, "|") != strings.Join(c.want, "|") || rec != c.rec {
				t.Errorf("Expand(%q) = %q rec %d, want %q rec %d", c.target, got, rec, c.want, c.rec)
			}
			if cs[0].Path != c.target || cs[0].Dir != c.dir {
				t.Errorf("narrowest %+v", cs[0])
			}
		})
	}
}

// A directory holding home is not offered: its parent's .git is not a root.
func TestGitRoot_AboveHome(t *testing.T) {
	d := tmp(t)
	mkdirs(t, filepath.Join(d, ".git"))
	home := filepath.Join(d, "home")
	touch(t, filepath.Join(home, "a", "f"))
	if r := GitRoot(filepath.Join(home, "a", "f"), home); r != "" {
		t.Errorf("root above home: %q", r)
	}
	if r := GitRoot(filepath.Join(home, "a", "f"), ""); r != d {
		t.Errorf("no home: %q, want %q", r, d)
	}
}

// A worktree's .git is a file; a nested repository is the nearer root.
func TestGitRoot_WorktreeAndNested(t *testing.T) {
	d := tmp(t)
	wt := filepath.Join(d, "wt")
	touch(t, filepath.Join(wt, ".git"))
	touch(t, filepath.Join(wt, "a", "f"))
	if r := GitRoot(filepath.Join(wt, "a", "f"), ""); r != wt {
		t.Errorf("worktree: %q", r)
	}
	inner := filepath.Join(wt, "vendor", "lib")
	mkdirs(t, filepath.Join(inner, ".git"))
	if r := GitRoot(filepath.Join(inner, "x", "missing.go"), ""); r != inner {
		t.Errorf("nested, missing tail: %q", r)
	}
}

func TestParseExpand(t *testing.T) {
	d := tmp(t)
	f := filepath.Join(d, "sub", "f.go")
	touch(t, f)
	other := filepath.Join(d, "other")
	mkdirs(t, other)
	cs, _ := Expand(f, false, "")
	for _, c := range []struct {
		ans, path, note string
	}{
		{cs[0].Label, f, ""},
		{cs[1].Label, filepath.Join(d, "sub"), ""},
		{cs[1].Label + " — only for the tests", filepath.Join(d, "sub"), "only for the tests"},
		{"yes, for this session", f, ""}, // the allow words again: the narrowest
		{"sure", f, ""},
		{"no, just the file", f, "just the file"}, // no widening
		{"", f, ""},
		{other, other, ""},
		{other + "/", other, ""},
		{d + "/sub/../other", other, ""},
		{d + "/*.go", f, d + "/*.go (a glob: dun opens a path, not a pattern; opened " + f + " only)"},
		{"just the tests please", f, "just the tests please"},
		{"/", f, "/ (not the whole filesystem; opened " + f + " only)"},
	} {
		got, note, clear := ParseExpand(c.ans, cs)
		if got.Path != c.path || note != c.note || clear != (c.ans != "just the tests please") {
			t.Errorf("ParseExpand(%q) = %q %q %v, want %q %q", c.ans, got.Path, note, clear, c.path, c.note)
		}
	}
	if got, note, _ := ParseExpand(d+"/missing", cs); got.Path != f || !strings.Contains(note, "opened "+f+" only") {
		t.Errorf("missing: %q %q", got.Path, note)
	}
	// A typed path through a link is its real path.
	link := filepath.Join(d, "link")
	if err := os.Symlink(other, link); err == nil {
		if got, _, _ := ParseExpand(link, cs); got.Path != other || !got.Dir {
			t.Errorf("link: %+v", got)
		}
	}
}

func TestOptionKind(t *testing.T) {
	for o, want := range map[string]string{
		AllowSession: KindAllowOnce, AllowProject: KindAllowAlways, AllowGlobal: KindAllowAlways, Deny: KindRejectOnce,
		"just this file: /a/f": KindAllowOnce, "git root: /a/": KindAllowOnce, "No, thanks": KindRejectOnce,
	} {
		if got := OptionKind(o); got != want {
			t.Errorf("OptionKind(%q) = %q, want %q", o, got, want)
		}
	}
}

// A path typed in the note beside a choice is the directory meant.
func TestParseExpand_PathInNote(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	choices, _ := Expand(f, false, "")
	c, note, clear := ParseExpand(choices[len(choices)-1].Label+" — "+other, choices)
	if !clear || c.Path != realPath(other) || !c.Dir || note != "" {
		t.Fatalf("got %+v %q %v, want %s", c, note, clear, other)
	}
	c, note, _ = ParseExpand(choices[0].Label+" — not a path", choices)
	if c.Path != choices[0].Path || note != "not a path" {
		t.Fatalf("plain note: %+v %q", c, note)
	}
}
