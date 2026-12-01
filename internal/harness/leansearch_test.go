package harness

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/proto"
)

func leanSearchHarness(t *testing.T, opts ...func(*Config)) (*Harness, *fakeRag, string) {
	t.Helper()
	rag := &fakeRag{}
	h, ws := leanHarness(t, append([]func(*Config){func(c *Config) { c.Rag = rag }}, opts...)...)
	rag.code = map[string][]proto.RagHit{
		"code": {
			{Path: "file://" + ws + "/internal/a/retry.go", StartLine: 10, EndLine: 31, Symbol: "Backoff.Next", Score: 0.9,
				Text: "func (b *Backoff) Next() time.Duration {\n\n\td := b.base << b.n\n\tb.n++\n\treturn d\n}"},
			{Path: "file://" + ws + "/cmd/main.go", StartLine: 5, EndLine: 6, Score: 0.5, Text: "retry := true"},
		},
		"docs": {{Path: "file://" + ws + "/docs/retry.md", Symbol: "Retry.Policy", Score: 0.4, Text: "# Retry policy\nbackoff doubles"}},
	}
	return h, rag, ws
}

func TestLeanSearch_Compact(t *testing.T) {
	h, rag, _ := leanSearchHarness(t)
	out, msg := ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "retry backoff"})
	if msg != "" {
		t.Fatal(msg)
	}
	for _, want := range []string{"code:\ninternal/a/retry.go:10-30 Backoff.Next [0.90]\n    func (b *Backoff) Next() time.Duration {\n    d := b.base << b.n\n    b.n++\n",
		"cmd/main.go:5 [0.50]", "docs:\ndocs/retry.md Retry.Policy [0.40]\n    # Retry policy"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "return d") {
		t.Errorf("more than 3 snippet lines:\n%s", out)
	}
	rag.mu.Lock()
	defer rag.mu.Unlock()
	if len(rag.searches) != 3 || rag.searches[0].Limit != leanSearchDefault || rag.searches[0].Root == "" {
		t.Errorf("searches: %+v", rag.searches)
	}
}

func TestLeanSearch_InPathLimitAndChild(t *testing.T) {
	h, rag, _ := leanSearchHarness(t)
	child := ctl.NewToken()
	h.lean.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
	out, msg := ctlCall(t, h, child, "search", map[string]any{"query": "retry", "in": "code", "path": "internal/**/*.go", "limit": "1"})
	if msg != "" || !strings.Contains(out, "retry.go") || strings.Contains(out, "main.go") || strings.Contains(out, "docs:") {
		t.Fatalf("%q %q", out, msg)
	}
	rag.mu.Lock()
	s := rag.searches[len(rag.searches)-1]
	rag.mu.Unlock()
	if !strings.HasSuffix(s.Filter.PathPrefix, "/internal") || s.Index != "code" {
		t.Errorf("prefix %q index %q", s.Filter.PathPrefix, s.Index)
	}
	// a bare glob matches the name anywhere
	if out, _ = ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "retry", "path": "main.go"}); !strings.Contains(out, "cmd/main.go") || strings.Contains(out, "retry.go") {
		t.Errorf("bare glob: %q", out)
	}
	if _, msg = ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "x", "in": "web"}); !strings.Contains(msg, "one of code,docs") {
		t.Errorf("bad --in: %q", msg)
	}
	if _, msg = ctlCall(t, h, h.lean.token, "search", map[string]any{"query": " "}); !strings.Contains(msg, "a query") {
		t.Errorf("no query: %q", msg)
	}
}

func TestLeanSearch_DundDownAndSwitch(t *testing.T) {
	h, rag, _ := leanSearchHarness(t)
	rag.setDown(true)
	out, _ := ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "retry"})
	if !strings.Contains(out, "dund is not reachable; use grep") {
		t.Errorf("down: %q", out)
	}
	// DUN_CODE_SEARCH=0: no code or docs, no prompt line for them.
	off, _, _ := leanSearchHarness(t, func(c *Config) { c.NoCodeSearch = true })
	out, _ = ctlCall(t, off, off.lean.token, "search", map[string]any{"query": "retry", "in": "code"})
	if !strings.Contains(out, "DUN_CODE_SEARCH=0") || strings.Contains(out, "retry.go") {
		t.Errorf("off: %q", out)
	}
	if line := off.leanSearchLine(); strings.Contains(line, "code") || !strings.Contains(line, "notes") || strings.Contains(line, "docs") {
		t.Errorf("off line: %q", line)
	}
	if line := h.leanSearchLine(); !strings.Contains(line, "--in code,docs,memory,sessions") || !strings.Contains(h.Session.System, line) {
		t.Errorf("line: %q", line)
	}
	none, _ := leanHarness(t)
	if none.leanSearchLine() != "" || strings.Contains(none.Session.System, "dunctl search") {
		t.Error("line with no source")
	}
}

func TestLeanSearch_NotesAndBound(t *testing.T) {
	h, rag, ws := leanSearchHarness(t)
	rag.setDown(true) // notes on disk
	if out, _ := ctlCall(t, h, h.lean.token, "memory.add", map[string]any{"content": "Deploys go through make site-push.", "question": "how do I deploy?"}); !strings.HasPrefix(out, "saved") {
		t.Fatal(out)
	}
	out, _ := ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "deploy", "in": "notes"})
	if !strings.Contains(out, "memory:") || !strings.Contains(out, "how do I deploy?") {
		t.Errorf("notes: %q", out)
	}
	rag.setDown(false)
	var many []proto.RagHit
	for i := 0; i < 40; i++ {
		many = append(many, proto.RagHit{Path: "file://" + filepath.Join(ws, "f", strings.Repeat("d", 200), "x.go"), StartLine: i + 1, EndLine: i + 3,
			Text: strings.Repeat("word ", 60) + "\n" + strings.Repeat("w", 400) + "\nthree"})
	}
	rag.mu.Lock()
	rag.code["code"] = many
	rag.mu.Unlock()
	out, _ = ctlCall(t, h, h.lean.token, "search", map[string]any{"query": "word", "in": "code", "limit": 20})
	if len(out) > leanSearchBytes+100 || !strings.Contains(out, "clipped") {
		t.Errorf("unbounded: %d bytes", len(out))
	}
}
