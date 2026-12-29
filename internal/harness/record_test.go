package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// engineStore opens path's store as the engine does: with its record.
func engineStore(t *testing.T, path string) *sessionStore {
	t.Helper()
	s, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.openRecord()
	return s
}

// oldEngineStore opens path's store as an engine from before the record:
// it writes the transcript only.
func oldEngineStore(t *testing.T, path string) *sessionStore {
	t.Helper()
	s, err := openSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// recordShape is the record's lines in order, one word each: an entry's id,
// or "mark:<kind>[:<entry or file>]".
func recordShape(path string) []string {
	var out []string
	for _, l := range readRecord(path).Lines {
		switch {
		case l.Entry != nil:
			out = append(out, l.Entry.ID)
		case l.Mark.Mark == markCleared:
			out = append(out, "cleared:"+l.Mark.File)
		case l.Mark.Mark == markGap:
			out = append(out, "gap:"+l.Mark.Entry+":"+l.Mark.File)
		default:
			out = append(out, l.Mark.Mark+":"+l.Mark.Entry)
		}
	}
	return out
}

func wantShape(t *testing.T, path string, want ...string) {
	t.Helper()
	got := recordShape(path)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("record:\n got %q\nwant %q", got, want)
	}
}

// recordEntry is the record's line for id.
func recordEntry(t *testing.T, path, id string) agent.Entry {
	t.Helper()
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil && l.Entry.ID == id {
			return *l.Entry
		}
	}
	t.Fatalf("no %s in the record: %q", id, recordShape(path))
	return agent.Entry{}
}

func entryLine(t *testing.T, e agent.Entry) string {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func writeTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Every path that adds to the store writes one record line per entry it
// adds, the transcript's bytes; an edit in place writes none, and the
// record keeps the entry as it entered.
func TestRecord_EveryAddPathWritesOneLine_EditsDoNot(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)

	s.Append(ctx, "x", agent.Entry{ID: "a", Kind: agent.KindUser, Content: "hello", CreatedAt: 1})
	s.publish(agent.Entry{ID: "p", Kind: agent.KindUser, Content: "queued", CreatedAt: 2})
	s.appendSilent(agent.Entry{ID: "q", Kind: agent.KindNotification, Content: "aside", CreatedAt: 3})
	s.Append(ctx, "x", agent.Entry{ID: "r1", Kind: agent.KindToolCall, ToolCallID: "c1", ToolName: "file_read", Content: `{}`, CreatedAt: 4})
	s.Append(ctx, "x", agent.Entry{ID: "r2", Kind: agent.KindToolResult, ToolCallID: "c1", ToolName: "file_read", Content: "the whole file", CreatedAt: 5})
	wantShape(t, path, "a", "p", "q", "r1", "r2")

	// The transcript's line and the record's are the same bytes.
	tr, _ := os.ReadFile(path)
	rec, _ := os.ReadFile(recordPath(path))
	if !strings.Contains(string(rec), strings.SplitN(string(tr), "\n", 2)[0]+"\n") {
		t.Fatalf("the record's line for a is not the transcript's:\n%s\n%s", tr, rec)
	}

	// Edits in place: nothing new in the record, the original kept.
	if n := s.replaceContents(map[string]string{"r2": "[stub]"}); n != 1 {
		t.Fatalf("replaceContents changed %d", n)
	}
	s.setText("a", "described")
	wantShape(t, path, "a", "p", "q", "r1", "r2")
	if got := recordEntry(t, path, "r2").Content; got != "the whole file" {
		t.Fatalf("the record took the edit: %q", got)
	}

	// recap: the replacement and the citation, two lines.
	s.recap([]agent.Entry{{ID: "p"}, {ID: "q"}},
		agent.Entry{ID: "rep", Kind: agent.KindAssistant, Content: "summary", CreatedAt: 6},
		agent.Entry{ID: "cite", Kind: kindRecap, Content: "recap: 2 entries → x.recap1.jsonl", CreatedAt: 7})
	// Compact: its marker.
	if err := s.Compact(ctx, "x", agent.Compaction{Subsumes: []agent.Entry{{ID: "a"}}, Marker: agent.Entry{ID: "m1", Kind: agent.KindCompaction, Content: "fold", CreatedAt: 8}}); err != nil {
		t.Fatal(err)
	}
	// reRoot: its marker.
	if err := s.reRoot(ctx, []agent.Entry{{ID: "rep"}}, agent.Entry{ID: "m2", Kind: agent.KindCompaction, Content: "rescue", CreatedAt: 9}); err != nil {
		t.Fatal(err)
	}
	wantShape(t, path, "a", "p", "q", "r1", "r2", "rep", "cite", "m1", "m2")
	// The transcript is the model's context: the folded entries are gone
	// from it, never from the record.
	if got := oldEngineStore(t, path).Loaded(); got != 5 {
		t.Fatalf("transcript has %d entries, want 5 (r1 r2 cite m1 m2)", got)
	}

	// A reopen appends nothing: the record has every transcript entry.
	engineStore(t, path)
	wantShape(t, path, "a", "p", "q", "r1", "r2", "rep", "cite", "m1", "m2")
}

// dropEntry writes a drop line; the entry stays where it entered.
func TestRecord_DropWritesATombstone(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	s := engineStore(t, path)
	s.Append(context.Background(), "x", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "with an image"})
	s.dropEntry("u1")
	s.dropEntry("none") // not in the store: no line
	wantShape(t, path, "u1", "drop:u1")
	// The reopen does not bring u1 back.
	engineStore(t, path)
	wantShape(t, path, "u1", "drop:u1")
}

// /clear writes a cleared line naming the transcript it set aside, and the
// record goes on under the same id.
func TestRecord_ResetWritesAClearedLine(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "before", Kind: agent.KindUser, Content: "one"})
	cleared := s.Reset()
	if cleared == "" {
		t.Fatal("Reset set nothing aside")
	}
	s.Append(ctx, "x", agent.Entry{ID: "after", Kind: agent.KindUser, Content: "two"})
	wantShape(t, path, "before", "cleared:"+filepath.Base(cleared), "after")
	// A reopen finds the cleared file named: it is not read again.
	engineStore(t, path)
	wantShape(t, path, "before", "cleared:"+filepath.Base(cleared), "after")
}

// A torn last line is not read, and the engine's open cuts it off, so the
// next line is whole.
func TestRecord_TornTailDropped(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "a", Kind: agent.KindUser, Content: "one"})
	f, err := os.OpenFile(recordPath(path), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, `{"ID":"torn","Kind":"assis`)
	f.Close()
	wantShape(t, path, "a")

	s2 := engineStore(t, path)
	s2.Append(ctx, "x", agent.Entry{ID: "b", Kind: agent.KindAssistant, Content: "two"})
	wantShape(t, path, "a", "b")
	rr := readRecord(path)
	if rr.Lines[0].Seq != 1 || rr.Lines[1].Seq != 2 {
		t.Fatalf("seqs %d %d, want 1 2", rr.Lines[0].Seq, rr.Lines[1].Seq)
	}
}

// Past a segment's size the record starts another; past the cap the
// oldest whole segment goes, and the reader says where history starts.
func TestRecord_CapDropsTheOldestSegment(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	s.rec.seg, s.rec.limit = 1<<10, 3<<10 // three segments of 1 KiB at most
	body := strings.Repeat("x", 200)
	for i := 1; i <= 40; i++ {
		s.Append(ctx, "x", agent.Entry{ID: fmt.Sprintf("e%02d", i), Kind: agent.KindUser, Content: body, CreatedAt: int64(i)})
	}
	segs := recordSegments(path)
	if len(segs) != 2 {
		t.Fatalf("older segments %v, want 2 (the cap leaves room for the live one)", segs)
	}
	var total int64
	for _, f := range recordFiles(path) {
		st, _ := os.Stat(f)
		total += st.Size()
	}
	if total > 3<<10 {
		t.Fatalf("the record is %d bytes, over the 3 KiB cap", total)
	}
	rr := readRecord(path)
	if !rr.Dropped || rr.Start <= 1 {
		t.Fatalf("Dropped %v, Start %d: the reader does not say history was cut", rr.Dropped, rr.Start)
	}
	if rr.Lines[0].Seq != rr.Start || rr.Lines[0].Entry.ID != fmt.Sprintf("e%02d", rr.Start) {
		t.Fatalf("history starts at seq %d, first line seq %d id %s", rr.Start, rr.Lines[0].Seq, rr.Lines[0].Entry.ID)
	}
	for i, l := range rr.Lines {
		if l.Seq != rr.Start+uint64(i) {
			t.Fatalf("line %d has seq %d, want %d: seqs run on across segments", i, l.Seq, rr.Start+uint64(i))
		}
	}
	if last := rr.Lines[len(rr.Lines)-1]; last.Entry.ID != "e40" || last.Seq != 40 {
		t.Fatalf("the newest line is %s seq %d", last.Entry.ID, last.Seq)
	}
	// A reopen counts on from the newest seq.
	s2 := engineStore(t, path)
	s2.Append(ctx, "x", agent.Entry{ID: "e41", Kind: agent.KindUser, Content: "after", CreatedAt: 41})
	rr = readRecord(path)
	if last := rr.Lines[len(rr.Lines)-1]; last.Entry.ID != "e41" || last.Seq != 41 {
		t.Fatalf("after reopen the newest line is %s seq %d", last.Entry.ID, last.Seq)
	}
}

// The first open of a session written before the record seeds it: the
// cleared transcript and its cleared line, a recap's sidecar before its
// replacement, a rehead stub as its original, a fold as a gap naming its
// text, an original whose stub a fold took before that fold.
func TestRecord_SeedFromClearedRecapReheadFold(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	path := testSessionFile(t, dir)
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	at := func(n int64) int64 { return n * 1000 }

	// Before /clear.
	cleared := filepath.Join(dir, stem+".cleared.20261201T100000.jsonl")
	writeTestFile(t, cleared,
		entryLine(t, agent.Entry{ID: "c1", Kind: agent.KindUser, Content: "first", CreatedAt: at(1)})+
			entryLine(t, agent.Entry{ID: "c2", Kind: agent.KindAssistant, Content: "ok", CreatedAt: at(2)}))
	// The recap's span.
	recap1 := filepath.Join(dir, stem+".recap1.jsonl")
	if err := writeSidecar(recap1, []agent.Entry{
		{ID: "x1", Kind: agent.KindUser, Content: "recapped ask", CreatedAt: at(5)},
		{ID: "x2", Kind: agent.KindAssistant, Content: "recapped answer", CreatedAt: at(6)},
	}); err != nil {
		t.Fatal(err)
	}
	// Two rehead originals: one still stubbed in the transcript, one whose
	// stub the fold took.
	if err := writeSidecar(filepath.Join(dir, stem+".rehead1.jsonl"), []agent.Entry{
		{ID: "o1", Kind: agent.KindToolResult, ToolCallID: "k0", Content: "folded original", CreatedAt: at(3)},
		{ID: "s2", Kind: agent.KindToolResult, ToolCallID: "k2", Content: "the original read", CreatedAt: at(10)},
	}); err != nil {
		t.Fatal(err)
	}
	// The fold's text.
	writeTestFile(t, filepath.Join(dir, stem+".folds", foldFileName("fold-m1")), "# fold\n")
	// The transcript now.
	writeTestFile(t, path,
		entryLine(t, agent.Entry{ID: "m1", Kind: agent.KindCompaction, Content: "fold summary", CreatedAt: at(4)})+
			entryLine(t, agent.Entry{ID: "rep", Kind: agent.KindAssistant, Content: "recap summary", CreatedAt: at(7)})+
			entryLine(t, agent.Entry{ID: "cite", Kind: kindRecap, Content: "recap: 2 entries (~30 chars) → " + filepath.Base(recap1), CreatedAt: at(7) + 1})+
			entryLine(t, agent.Entry{ID: "s1", Kind: agent.KindToolCall, ToolCallID: "k2", ToolName: "file_read", Content: `{}`, CreatedAt: at(9)})+
			entryLine(t, agent.Entry{ID: "s2", Kind: agent.KindToolResult, ToolCallID: "k2", ToolName: "file_read", Content: reheadStubPrefix + "stub]", CreatedAt: at(10)})+
			entryLine(t, agent.Entry{ID: "u", Kind: agent.KindUser, Content: "now", CreatedAt: at(11)}))

	engineStore(t, path)
	wantShape(t, path,
		"c1", "c2", "cleared:"+filepath.Base(cleared),
		"o1", "gap:m1:"+filepath.Join(stem+".folds", foldFileName("fold-m1")), "m1",
		"x1", "x2", "rep", "cite",
		"s1", "s2", "u")
	if got := recordEntry(t, path, "s2").Content; got != "the original read" {
		t.Fatalf("s2 seeded as %q, want its original", got)
	}
	// Seeded once: a reopen adds nothing.
	engineStore(t, path)
	if got := len(readRecord(path).Lines); got != 13 {
		t.Fatalf("a reopen changed the record: %d lines, %q", got, recordShape(path))
	}
}

// An engine from before the record (a rollback) appends to the transcript
// alone; the next open appends what it wrote, once.
func TestRecord_ReconcileAfterAnOldEngineAppend(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "n1", Kind: agent.KindUser, Content: "new engine"})

	old := oldEngineStore(t, path)
	old.Append(ctx, "x", agent.Entry{ID: "o1", Kind: agent.KindAssistant, Content: "old engine"})
	old.Append(ctx, "x", agent.Entry{ID: "o2", Kind: agent.KindUser, Content: "old engine again"})
	wantShape(t, path, "n1") // the old engine wrote no record line

	s2 := engineStore(t, path)
	s2.Append(ctx, "x", agent.Entry{ID: "n2", Kind: agent.KindAssistant, Content: "back"})
	wantShape(t, path, "n1", "o1", "o2", "n2")
}

// An old engine that folded leaves a marker the record never saw: the next
// open writes a gap before it, naming the fold's text, and the entries the
// old engine appended and then folded are lost but for that text.
func TestRecord_ReconcileAfterAnOldEngineFold(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	path := testSessionFile(t, dir)
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "n1", Kind: agent.KindUser, Content: "new engine", CreatedAt: 1})

	old := oldEngineStore(t, path)
	old.Append(ctx, "x", agent.Entry{ID: "o1", Kind: agent.KindAssistant, Content: "old, then folded", CreatedAt: 2})
	if err := old.Compact(ctx, "x", agent.Compaction{Subsumes: []agent.Entry{{ID: "n1"}, {ID: "o1"}},
		Marker: agent.Entry{ID: "om", Kind: agent.KindCompaction, Content: "old fold", CreatedAt: 3}}); err != nil {
		t.Fatal(err)
	}
	fold := filepath.Join(stem+".folds", foldFileName("fold-om"))
	writeTestFile(t, filepath.Join(dir, fold), "# old fold\n")
	old.Append(ctx, "x", agent.Entry{ID: "o2", Kind: agent.KindUser, Content: "after the fold", CreatedAt: 4})

	engineStore(t, path)
	wantShape(t, path, "n1", "gap:om:"+fold, "om", "o2")
}

// An engine from before the record lists the session once and no child
// for the record, and /close removes it with the session.
func TestRecord_AnOldEngineIgnoresIt(t *testing.T) {
	home := testHome(t)
	_ = home
	root := t.TempDir()
	dir := RootDir(root)
	path := filepath.Join(dir, "sid.jsonl")
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "a", Kind: agent.KindUser, Content: "hi"})
	writeTestFile(t, recordSegmentPath(path, 1), `{"dunRecord":"segment","seq":1}`+"\n")
	child := filepath.Join(dir, "sid.sub1.jsonl")
	cs := engineStore(t, child)
	cs.Append(ctx, "x", agent.Entry{ID: "c", Kind: agent.KindUser, Content: "child"})
	if _, err := os.Stat(recordPath(child)); err != nil {
		t.Fatalf("the child has no record: %v", err)
	}

	if ids := SessionIDsIn(dir); strings.Join(ids, ",") != "sid" {
		t.Fatalf("sessions %q, want only sid", ids)
	}
	for _, p := range []string{recordPath(child), recordPath(path), recordSegmentPath(path, 1)} {
		if n, ok := subNumFromPath(path, p); ok {
			t.Fatalf("%s reads as child %d", filepath.Base(p), n)
		}
	}
	if n, ok := subNumFromPath(path, child); !ok || n != 1 {
		t.Fatalf("the child is not child 1: %d %v", n, ok)
	}

	// A prune keeps the record (an archive); /close removes it.
	if !pruneTranscript(root, "sid") {
		t.Fatal("prune removed no transcript")
	}
	if _, err := os.Stat(recordPath(path)); err != nil {
		t.Fatalf("a prune removed the record: %v", err)
	}
	ForgetSession(root, "sid")
	for _, p := range []string{recordPath(path), recordSegmentPath(path, 1), recordPath(child)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("/close left %s: %v", filepath.Base(p), err)
		}
	}
}

// A crash between an entry's two writes leaves it in the transcript, its
// work item not in the ledger: the item is handed again and runs twice,
// never lost (items.go). The transcript is written first.
func TestRecord_ACrashBetweenTheWritesKeepsTheEntry(t *testing.T) {
	dir := t.TempDir()
	path := testSessionFile(t, dir)
	s := engineStore(t, path)
	crashed := t.TempDir()
	var snap string
	betweenWrites = func() {
		snap = testSessionFile(t, crashed)
		for _, f := range []string{path, recordPath(path)} {
			b, _ := os.ReadFile(f)
			to := snap
			if f != path {
				to = recordPath(snap)
			}
			if err := os.WriteFile(to, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { betweenWrites = nil })
	s.publish(agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "the item's words", CreatedAt: 1}, "w1")
	betweenWrites = nil
	tr, _ := os.ReadFile(snap)
	if !strings.Contains(string(tr), "the item's words") {
		t.Fatal("at the crash the transcript lacks the entry: the item would be lost")
	}
	s2 := engineStore(t, snap)
	if s2.ledger["w1"] {
		t.Fatal("the ledger has the item at the crash: its entry is not in the record")
	}
}
