package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileAsked reads a transcript once: a no is read on from where it stopped
// as the file grows, a yes is kept, a file that shrank is read again, and
// a last line still being written is not taken as read.
func TestFileAskedReadsOn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	notice := `{"Kind":"notice","Text":"x"}` + "\n"
	user := `{"Kind":"user","Text":"hi"}` + "\n"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	appendTo := func(s string) {
		t.Helper()
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Repeat(notice, 1000))
	if fileAsked(p) {
		t.Fatal("notices only: asked")
	}
	if c := askedCache[p]; c.size != int64(1000*len(notice)) || c.asked {
		t.Fatalf("cache after a no: %+v", c)
	}
	// Half a user line: not asked yet (its JSON is not whole), and not kept.
	appendTo(user[:10])
	if !fileAsked(p) { // not JSON: counted as asked, as a file that cannot be read
		t.Fatal("a broken last line is kept, as before")
	}
	if c := askedCache[p]; c.asked || c.size != int64(1000*len(notice)) {
		t.Fatalf("a partial line was kept: %+v", c)
	}
	appendTo(user[10:])
	if !fileAsked(p) {
		t.Fatal("a user message appended: not asked")
	}
	if !askedCache[p].asked {
		t.Fatal("the yes was not kept")
	}
	// Rewritten shorter (a clear): read again.
	write(notice)
	if fileAsked(p) {
		t.Fatal("a rewritten file kept the old yes")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p), "gone.jsonl")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if fileAsked(filepath.Join(filepath.Dir(p), "gone.jsonl")) {
		t.Fatal("a missing file: asked")
	}
}
