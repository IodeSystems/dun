// Package ragtest is rag.Backend's contract, in one place: every backend's
// tests call Run with a function that opens it on a root, and each subtest
// checks one promise rag.Backend's doc makes.
package ragtest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/rag"
)

// Open opens a backend on root. The same root opened again (after Close)
// must see what the first one wrote.
type Open func(t *testing.T, root string) rag.Backend

var (
	notes = rag.Space{Owner: "host-a", Name: "notes"}
	other = rag.Space{Owner: "host-b", Name: "notes"}
)

// Run runs the contract against open.
func Run(t *testing.T, open Open) {
	t.Run("UnknownSpaceIsEmptyAndMadeByNothing", func(t *testing.T) { unknownSpace(t, open) })
	t.Run("RefusesBadSpacesAndDocs", func(t *testing.T) { refuses(t, open) })
	t.Run("EnqueueProcessSearch", func(t *testing.T) { enqueueProcessSearch(t, open) })
	t.Run("PendingJobsSurviveClose", func(t *testing.T) { durable(t, open) })
	t.Run("ReingestReplacesTheDocument", func(t *testing.T) { reingest(t, open) })
	t.Run("Forget", func(t *testing.T) { forget(t, open) })
	t.Run("UnreadableSourceFailsItsJob", func(t *testing.T) { unreadable(t, open) })
}

func backend(t *testing.T, open Open, root string) rag.Backend {
	t.Helper()
	b := open(t, root)
	t.Cleanup(func() { b.Close() })
	return b
}

func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func process(t *testing.T, b rag.Backend, sp rag.Space) int {
	t.Helper()
	n, err := b.Process(context.Background(), sp)
	if err != nil {
		t.Fatalf("process %s: %v", sp, err)
	}
	return n
}

func search(t *testing.T, b rag.Backend, sp rag.Space, q string) []rag.Hit {
	t.Helper()
	hs, err := b.Search(context.Background(), sp, q, 10)
	if err != nil {
		t.Fatalf("search %s %q: %v", sp, q, err)
	}
	return hs
}

func paths(hs []rag.Hit) []string {
	var out []string
	for _, h := range hs {
		if !slices.Contains(out, h.Path) {
			out = append(out, h.Path)
		}
	}
	return out
}

func jobs(t *testing.T, b rag.Backend, sp rag.Space) []rag.Job {
	t.Helper()
	js, err := b.Jobs(sp, 0)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

func jobOf(t *testing.T, b rag.Backend, sp rag.Space, id int64) rag.Job {
	t.Helper()
	for _, j := range jobs(t, b, sp) {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("%s: no job %d", sp, id)
	return rag.Job{}
}

func unknownSpace(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	if hs := search(t, b, notes, "anything"); len(hs) != 0 {
		t.Errorf("search of an unknown space = %v", hs)
	}
	if js := jobs(t, b, notes); len(js) != 0 {
		t.Errorf("jobs of an unknown space = %v", js)
	}
	if ok, err := b.Forget(notes, "/nope.md"); err != nil || ok {
		t.Errorf("forget in an unknown space = %v, %v", ok, err)
	}
	if n := process(t, b, notes); n != 0 {
		t.Errorf("process of an unknown space ran %d", n)
	}
	if sps, err := b.Spaces(); err != nil || len(sps) != 0 {
		t.Errorf("spaces after reads = %v, %v: a read made one", sps, err)
	}
}

func refuses(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	dir := t.TempDir()
	good := write(t, dir, "a.md", "alpha")
	for _, sp := range []rag.Space{{Owner: "", Name: "x"}, {Owner: "Host", Name: "x"}, {Owner: "h", Name: "a__b"}, {Owner: "h", Name: "../x"}} {
		if _, err := b.Enqueue(sp, rag.Doc{Path: good}); err == nil {
			t.Errorf("enqueue to space %+v was accepted", sp)
		}
	}
	for _, d := range []rag.Doc{{Path: "a.md"}, {Path: filepath.Join(dir, "missing.md")}, {Path: dir}} {
		if _, err := b.Enqueue(notes, d); err == nil {
			t.Errorf("enqueue of %+v was accepted", d)
		}
	}
	if _, err := b.Search(context.Background(), notes, "  ", 5); err == nil {
		t.Error("an empty query was accepted")
	}
}

func enqueueProcessSearch(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	dir := t.TempDir()
	zebra := write(t, dir, "zebra.md", "# Stripes\n\nThe zebra grazes on the savanna at dawn.\n")
	lemur := write(t, dir, "lemur.txt", "A lemur climbs the baobab tree in Madagascar.\n")
	ids, err := b.Enqueue(notes, rag.Doc{Path: zebra, Title: "Zebra"}, rag.Doc{Path: lemur})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("ids = %v", ids)
	}
	if j := jobOf(t, b, notes, ids[0]); j.State != rag.Pending || j.Path != zebra || j.Title != "Zebra" {
		t.Errorf("queued job = %+v", j)
	}
	again, err := b.Enqueue(notes, rag.Doc{Path: zebra})
	if err != nil || len(again) != 1 || again[0] != ids[0] {
		t.Errorf("enqueue of a pending path = %v, %v; want the pending job %d", again, err, ids[0])
	}
	if sps, err := b.Spaces(); err != nil || !slices.Equal(sps, []rag.Space{notes}) {
		t.Errorf("spaces = %v, %v", sps, err)
	}
	if n := process(t, b, notes); n != 2 {
		t.Errorf("process ran %d jobs, want 2", n)
	}
	for _, id := range ids {
		if j := jobOf(t, b, notes, id); j.State != rag.Done || j.Fragments < 1 || j.Error != "" {
			t.Errorf("processed job = %+v", j)
		}
	}
	if n := process(t, b, notes); n != 0 {
		t.Errorf("a second process ran %d jobs", n)
	}
	// The first hit, not the only one: a backend with vectors may rank the
	// other document too, below it.
	hs := search(t, b, notes, "zebra")
	if len(hs) == 0 || hs[0].Path != zebra || hs[0].Title != "Zebra" || !strings.Contains(hs[0].Text, "zebra") {
		t.Errorf("search zebra = %v, want %s (Zebra) first", hs, zebra)
	}
	if got := paths(search(t, b, notes, "baobab")); len(got) == 0 || got[0] != lemur {
		t.Errorf("search baobab = %v, want %s first", got, lemur)
	}
	if hs := search(t, b, other, "zebra"); len(hs) != 0 {
		t.Errorf("another space saw %v", hs)
	}
}

func durable(t *testing.T, open Open) {
	root := t.TempDir()
	p := write(t, t.TempDir(), "kept.md", "the heron waits in the reeds\n")
	b := open(t, root)
	ids, err := b.Enqueue(notes, rag.Doc{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enqueue(notes, rag.Doc{Path: p}); err == nil {
		t.Error("a closed backend took an enqueue")
	}
	b = backend(t, open, root)
	if j := jobOf(t, b, notes, ids[0]); j.State != rag.Pending {
		t.Errorf("after reopen, job = %+v", j)
	}
	if n := process(t, b, notes); n != 1 {
		t.Errorf("process after reopen ran %d", n)
	}
	if got := paths(search(t, b, notes, "heron")); !slices.Equal(got, []string{p}) {
		t.Errorf("search heron = %v", got)
	}
}

func reingest(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	p := write(t, t.TempDir(), "doc.md", "the otter swims\n")
	first, err := b.Enqueue(notes, rag.Doc{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	process(t, b, notes)
	write(t, filepath.Dir(p), "doc.md", "the beaver builds\n")
	second, err := b.Enqueue(notes, rag.Doc{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	if second[0] == first[0] {
		t.Errorf("a done path was not queued again: job %d", second[0])
	}
	process(t, b, notes)
	for _, h := range search(t, b, notes, "otter") {
		if strings.Contains(h.Text, "otter") {
			t.Errorf("the old text is still found: %v", h)
		}
	}
	if hs := search(t, b, notes, "beaver"); len(hs) != 1 || hs[0].Path != p || !strings.Contains(hs[0].Text, "beaver") {
		t.Errorf("search beaver = %v, want the one new fragment of %s", hs, p)
	}
}

func forget(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	p := write(t, t.TempDir(), "gone.md", "the walrus naps\n")
	if _, err := b.Enqueue(notes, rag.Doc{Path: p}); err != nil {
		t.Fatal(err)
	}
	process(t, b, notes)
	if ok, err := b.Forget(notes, p); err != nil || !ok {
		t.Fatalf("forget = %v, %v", ok, err)
	}
	if hs := search(t, b, notes, "walrus"); len(hs) != 0 {
		t.Errorf("a forgotten document is found: %v", hs)
	}
	if ok, err := b.Forget(notes, p); err != nil || ok {
		t.Errorf("forget again = %v, %v", ok, err)
	}
}

func unreadable(t *testing.T, open Open) {
	b := backend(t, open, t.TempDir())
	p := write(t, t.TempDir(), "vanish.md", "the ibis\n")
	ids, err := b.Enqueue(notes, rag.Doc{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if n := process(t, b, notes); n != 1 {
		t.Errorf("process ran %d", n)
	}
	if j := jobOf(t, b, notes, ids[0]); j.State != rag.Error || j.Error == "" {
		t.Errorf("job of a vanished file = %+v, want an error", j)
	}
}
