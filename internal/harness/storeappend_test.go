package harness

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// rewritten is the file a full rewrite of entries would leave: the bytes the
// append path must match.
func rewritten(t *testing.T, entries []agent.Entry) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ref.jsonl")
	ref, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ref.mu.Lock()
	ref.entries = append([]agent.Entry(nil), entries...)
	ref.flushLocked()
	ref.mu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sameFile(t *testing.T, a os.FileInfo, path string) bool {
	t.Helper()
	b, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(a, b)
}

func statT(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

func fileOf(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A run of appends — Append, appendSilent, publish; a blobbed content and a
// media part among them — leaves the same bytes a full rewrite would, and
// goes through the append path (the file is never replaced).
func TestSessionStore_AppendEqualsRewrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	ctx := context.Background()
	s, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Append(ctx, "x", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "hello"})
	first := statT(t, path) // the first write after open is a rewrite
	big := strings.Repeat("y", blobThreshold+1)
	s.Append(ctx, "x", agent.Entry{ID: "2", Kind: agent.KindToolCall, ToolCallID: "t", ToolName: "bash", Content: `{"c":"ls"}`})
	s.Append(ctx, "x", agent.Entry{ID: "3", Kind: agent.KindToolResult, ToolCallID: "t", ToolName: "bash", Content: big,
		Parts: []llm.ContentPart{llm.ImageData("image/png", []byte("\x89PNGappended image"))}})
	s.appendSilent(agent.Entry{ID: "4", Kind: kindCommand, Content: "/plan drop"})
	s.publish(agent.Entry{ID: "5", Kind: agent.KindUser, Content: "more"})

	if !sameFile(t, first, path) {
		t.Fatal("an append replaced the file; want it appended to")
	}
	got := fileOf(t, path)
	if want := rewritten(t, s.entries); !bytes.Equal(got, want) {
		t.Fatalf("appended file differs from a full rewrite:\n got %q\nwant %q", got, want)
	}
	if bytes.Contains(got, []byte(big)) || bytes.Contains(got, []byte("appended image")) {
		t.Fatal("an appended entry inlined its blob or media")
	}
	re, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if re.Loaded() != 5 || re.entries[2].Content != big || len(re.entries[2].Parts) != 1 ||
		re.entries[2].Parts[0].ImageURL == nil || !strings.HasPrefix(re.entries[2].Parts[0].ImageURL.URL, "data:image/png") {
		t.Fatalf("reload lost the appended entries: %d %+v", re.Loaded(), re.entries)
	}
}

// Changing an earlier entry rewrites the file; the appends after it are
// cheap again and still match a rewrite.
func TestSessionStore_MutationRewrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	ctx := context.Background()
	s, _ := openSessionStore(path)
	for _, id := range []string{"1", "2", "3"} {
		s.Append(ctx, "x", agent.Entry{ID: id, Kind: agent.KindAssistant, Content: "reply " + id})
	}
	mutations := []struct {
		name string
		do   func()
	}{
		{"replaceContents", func() { s.replaceContents(map[string]string{"1": "clipped"}) }},
		{"setText", func() { s.setText("2", "described") }},
		{"dropEntry", func() { s.dropEntry("3") }},
		{"dropTagged", func() {
			s.appendSilent(agent.Entry{ID: "h", Kind: agent.KindNotification, Tag: "hint", Content: "be brief"})
			s.dropTagged("hint")
		}},
		{"Compact", func() {
			_ = s.Compact(ctx, "x", agent.Compaction{Subsumes: []agent.Entry{{ID: "1"}},
				Marker: agent.Entry{ID: "m", Kind: agent.KindCompaction, Content: "summary"}})
		}},
		{"reRoot", func() {
			_ = s.reRoot(ctx, []agent.Entry{{ID: "2"}}, agent.Entry{ID: "r", Kind: agent.KindCompaction, Content: "root"})
		}},
		{"recap", func() {
			s.recap([]agent.Entry{{ID: "m"}}, agent.Entry{ID: "rc", Kind: agent.KindAssistant, Content: "recap"},
				agent.Entry{ID: "cite", Kind: kindRecap, Content: "cited"})
		}},
	}
	for i, m := range mutations {
		before := statT(t, path)
		m.do()
		if sameFile(t, before, path) {
			t.Fatalf("%s: the file was not rewritten", m.name)
		}
		if got, want := fileOf(t, path), rewritten(t, s.entries); !bytes.Equal(got, want) {
			t.Fatalf("%s: file differs from the entries:\n got %q\nwant %q", m.name, got, want)
		}
		after := statT(t, path)
		s.Append(ctx, "x", agent.Entry{ID: "n" + string(rune('a'+i)), Kind: agent.KindUser, Content: "next"})
		if !sameFile(t, after, path) {
			t.Fatalf("%s: the append after a rewrite was not cheap", m.name)
		}
		if got, want := fileOf(t, path), rewritten(t, s.entries); !bytes.Equal(got, want) {
			t.Fatalf("after %s: appended file differs:\n got %q\nwant %q", m.name, got, want)
		}
	}
	s.Reset()
	if got := fileOf(t, path); len(got) != 0 {
		t.Fatalf("Reset left %q", got)
	}
	s.Append(ctx, "x", agent.Entry{ID: "z", Kind: agent.KindUser, Content: "fresh"})
	if got, want := fileOf(t, path), rewritten(t, s.entries); !bytes.Equal(got, want) {
		t.Fatalf("after Reset: %q, want %q", got, want)
	}
}

// A crash mid-append leaves a torn last line: load keeps the whole lines,
// and the next write is a rewrite, so the new entry is not glued to the
// torn bytes (which would hide it, and everything after it, from load).
func TestSessionStore_TornLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	ctx := context.Background()
	s, _ := openSessionStore(path)
	s.Append(ctx, "x", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "hello"})
	s.Append(ctx, "x", agent.Entry{ID: "2", Kind: agent.KindAssistant, Content: "hi"})
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"id":"3","kind":"user","content":"cut of`)
	f.Close()

	re, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if re.Loaded() != 2 {
		t.Fatalf("want the 2 whole entries, got %d", re.Loaded())
	}
	re.Append(ctx, "x", agent.Entry{ID: "4", Kind: agent.KindUser, Content: "after the crash"})
	re.Append(ctx, "x", agent.Entry{ID: "5", Kind: agent.KindAssistant, Content: "ok"})
	if got, want := fileOf(t, path), rewritten(t, re.entries); !bytes.Equal(got, want) {
		t.Fatalf("torn tail not repaired:\n got %q\nwant %q", got, want)
	}
	again, _ := openSessionStore(path)
	if again.Loaded() != 4 || again.entries[3].ID != "5" {
		t.Fatalf("want 4 entries ending in 5, got %d", again.Loaded())
	}
}

// A file changed by another hand (here truncated) is not appended to: its
// size is not the one this store wrote, so the write is a rewrite.
func TestSessionStore_ChangedUnderUs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	ctx := context.Background()
	s, _ := openSessionStore(path)
	s.Append(ctx, "x", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "hello"})
	s.Append(ctx, "x", agent.Entry{ID: "2", Kind: agent.KindAssistant, Content: "hi"})
	if err := os.Truncate(path, 5); err != nil {
		t.Fatal(err)
	}
	s.Append(ctx, "x", agent.Entry{ID: "3", Kind: agent.KindUser, Content: "again"})
	if got, want := fileOf(t, path), rewritten(t, s.entries); !bytes.Equal(got, want) {
		t.Fatalf("truncated file not rewritten:\n got %q\nwant %q", got, want)
	}
	os.Remove(path)
	s.Append(ctx, "x", agent.Entry{ID: "4", Kind: agent.KindAssistant, Content: "and"})
	if got, want := fileOf(t, path), rewritten(t, s.entries); !bytes.Equal(got, want) {
		t.Fatalf("removed file not rewritten whole:\n got %q\nwant %q", got, want)
	}
}
