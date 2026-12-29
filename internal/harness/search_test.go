package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/proto"
)

func searchHarness(t *testing.T, opts ...func(*Config)) (*Harness, *fakeRag, string) {
	t.Helper()
	rag := &fakeRag{}
	h, ws := harness(t, append([]func(*Config){func(c *Config) { c.Rag = rag }}, opts...)...)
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

func TestSearch_Compact(t *testing.T) {
	parallel(t)
	h, rag, _ := searchHarness(t)
	out, msg := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "retry backoff"})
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
	if len(rag.searches) != 4 || rag.searches[0].Limit != searchDefault*ragBoostPool || rag.searches[0].Root == "" {
		t.Errorf("searches: %+v", rag.searches)
	}
}

func TestSearch_InPathLimitAndChild(t *testing.T) {
	parallel(t)
	h, rag, _ := searchHarness(t)
	child := ctl.NewToken()
	h.control.srv.Allow(child, ctl.Caller{Session: "c1", Role: ctl.RoleChild, Ref: h})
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
	if out, _ = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "retry", "path": "main.go"}); !strings.Contains(out, "cmd/main.go") || strings.Contains(out, "retry.go") {
		t.Errorf("bare glob: %q", out)
	}
	if _, msg = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "x", "in": "web"}); !strings.Contains(msg, "one of code,docs") {
		t.Errorf("bad --in: %q", msg)
	}
	if _, msg = ctlCall(t, h, h.control.token, "search", map[string]any{"query": " "}); !strings.Contains(msg, "a query") {
		t.Errorf("no query: %q", msg)
	}
}

func TestSearch_DundDownAndSwitch(t *testing.T) {
	parallel(t)
	h, rag, _ := searchHarness(t)
	rag.setDown(true)
	out, _ := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "retry"})
	if !strings.Contains(out, "dund is not reachable; use grep") {
		t.Errorf("down: %q", out)
	}
	// DUN_CODE_SEARCH=0: no code or docs, no prompt line for them.
	off, _, _ := searchHarness(t, func(c *Config) { c.NoCodeSearch = true })
	out, _ = ctlCall(t, off, off.control.token, "search", map[string]any{"query": "retry", "in": "code"})
	if !strings.Contains(out, "DUN_CODE_SEARCH=0") || strings.Contains(out, "retry.go") {
		t.Errorf("off: %q", out)
	}
	if line := off.searchLine(); strings.Contains(line, "code") || !strings.Contains(line, "notes") || strings.Contains(line, "docs") {
		t.Errorf("off line: %q", line)
	}
	if line := h.searchLine(); !strings.Contains(line, "--in code,docs,memory,sessions") || !strings.Contains(h.Session.System, line) {
		t.Errorf("line: %q", line)
	}
	none, _ := harness(t)
	if none.searchLine() != "" || strings.Contains(none.Session.System, "dunctl search") {
		t.Error("line with no source")
	}
}

func TestSearch_NotesAndBound(t *testing.T) {
	parallel(t)
	h, rag, ws := searchHarness(t)
	rag.setDown(true) // notes on disk
	if out, _ := ctlCall(t, h, h.control.token, "memory.add", map[string]any{"content": "Deploys go through make site-push.", "question": "how do I deploy?"}); !strings.HasPrefix(out, "saved") {
		t.Fatal(out)
	}
	out, _ := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "deploy", "in": "notes"})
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
	out, _ = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "word", "in": "code", "limit": 20})
	if len(out) > searchBytes+100 || !strings.Contains(out, "clipped") {
		t.Errorf("unbounded: %d bytes", len(out))
	}
}

func TestSearch_TouchedOutranksEqual(t *testing.T) {
	h, rag, ws := searchHarness(t)
	rag.code["code"] = []proto.RagHit{
		{Path: "file://" + ws + "/a.go", StartLine: 1, EndLine: 3, Score: 0.50, Text: "alpha"},
		{Path: "file://" + ws + "/b.go", StartLine: 1, EndLine: 3, Score: 0.50, Text: "beta"},
	}
	pos := func() (int, int) {
		out, _ := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "x", "in": "code"})
		return strings.Index(out, "a.go"), strings.Index(out, "b.go")
	}
	if a, b := pos(); a > b {
		t.Fatalf("untouched: ties keep raglit order, a=%d b=%d", a, b)
	}
	h.noteTouch(ws+"/b.go", false)
	if a, b := pos(); b > a {
		t.Fatalf("read b.go should outrank equal a.go: a=%d b=%d", a, b)
	}
	if st := h.BoostStats(); st.Touched < 1 || st.Rescued != 0 {
		t.Errorf("stats %+v", st)
	}
}

func TestRagBoost_DecayAndPool(t *testing.T) {
	parallel(t)
	var ts touchSet
	ts.files = map[string]touch{"/w/a": {read: 1}, "/w/w": {written: 1}}
	if g := ts.boost("/w/a", 1); g < 1.299 || g > 1.301 {
		t.Errorf("read boost %v", g)
	}
	if g := ts.boost("/w/w", 1); g < 1.499 || g > 1.501 {
		t.Errorf("written boost %v", g)
	}
	if g := ts.boost("/w/w", 11); g < 1.249 || g > 1.251 { // 10 turns: the excess halves
		t.Errorf("decayed %v", g)
	}
	if g := ts.boost("/w/none", 1); g != 1 {
		t.Errorf("untouched %v", g)
	}
	// A touched hit beyond the limit moves into it: rescued.
	hits := []proto.RagHit{
		{Path: "file:///w/x", Score: 0.60}, {Path: "file:///w/y", Score: 0.55},
		{Path: "file:///w/w", Score: 0.50},
	}
	out, rescued := ts.rerank(hits, 2, 1)
	if !rescued || out[0].Path != "file:///w/w" {
		t.Errorf("%v %+v", rescued, out)
	}
}

func TestRagBoost_RootAndChildReadsJoinTheSet(t *testing.T) {
	parallel(t)
	h, _, ws := searchHarness(t)
	ok := func(context.Context, llm.ToolCall) (llm.ToolResult, error) { return llm.ToolResult{Text: "fine"}, nil }
	call := func(name, path string) llm.ToolCall {
		tc := llm.ToolCall{}
		tc.Function.Name, tc.Function.Arguments = name, `{"path":"`+path+`"}`
		return tc
	}
	d := withTrack(ok, h)
	_, _ = d(context.Background(), call("read", "r.go"))
	_, _ = d(context.Background(), call("write", ws+"/w.go"))
	h.touched.mu.Lock()
	defer h.touched.mu.Unlock()
	if h.touched.files[ws+"/r.go"].read == 0 || h.touched.files[ws+"/w.go"].written == 0 {
		t.Errorf("%+v", h.touched.files)
	}
}

// A source switched off for the project (rag.sources) is not in the prompt
// line, is not asked of dund, and says so when named; memory off removes the
// notes as DUN_MEMORY=0 does, for this project.
func TestSearch_SourceOff(t *testing.T) {
	h, rag, _ := searchHarness(t, func(*Config) { // after harness set DUN_HOME
		if err := os.WriteFile(filepath.Join(os.Getenv("DUN_HOME"), "mcp.json"), []byte(`{"rag":{"sources":{"docs":false,"memory":false}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if got := h.searchAvail(); strings.Join(got, ",") != "code,sessions" {
		t.Fatalf("avail %v, want code,sessions", got)
	}
	if line := h.searchLine(); strings.Contains(line, "docs") || strings.Contains(line, "notes") {
		t.Errorf("line names an off source: %q", line)
	}
	out, _ := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "retry"})
	if strings.Contains(out, "docs/retry.md") || !strings.Contains(out, "retry.go") {
		t.Errorf("search: %q", out)
	}
	rag.mu.Lock()
	for _, s := range rag.searches {
		if s.Index == "docs" {
			t.Errorf("docs asked of dund while off: %+v", s)
		}
	}
	rag.mu.Unlock()
	out, _ = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "retry", "in": "docs"})
	if !strings.Contains(out, "docs: off for this project") {
		t.Errorf("named: %q", out)
	}
	if h.memLink() != nil {
		t.Error("memory off must leave no memory link")
	}
}
