package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Touched files go to dund first, as their own rag_index (Paths): written
// before read, then the full walk.
func TestReindex_TouchedFilesFirstAndSeparate(t *testing.T) {
	parallel(t)
	rag := &fakeRag{}
	h, ws := harness(t, func(c *Config) { c.Rag = rag })
	for _, f := range []string{"r1.go", "w1.go", "r2.go"} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, 5*time.Second, func() bool { return len(rag.indexCalls()) >= 1 })
	n := len(rag.indexCalls())
	h.noteTouch(filepath.Join(ws, "r1.go"), false)
	h.noteTouch(filepath.Join(ws, "w1.go"), true)
	h.noteTouch(filepath.Join(ws, "r2.go"), false)
	h.noteTouch(filepath.Join(ws, "gone.go"), true) // not on disk: not sent
	h.codeReindex()
	waitFor(t, 5*time.Second, func() bool { return len(rag.indexCalls()) >= n+2 })
	calls := rag.indexCalls()[n:]
	first, bulk := calls[0], calls[1]
	if got := strings.Join(first.Paths, ","); got != filepath.Join(ws, "w1.go")+","+filepath.Join(ws, "r1.go")+","+filepath.Join(ws, "r2.go") {
		t.Errorf("first job paths: %v", first.Paths)
	}
	if len(bulk.Paths) != 0 || bulk.Root == "" {
		t.Errorf("walk job: %+v", bulk)
	}
}

// A file written and not yet in the index is found, marked; once dund says
// it is current, it is not marked.
func TestSearch_NotYetIndexed(t *testing.T) {
	parallel(t)
	h, rag, ws := searchHarness(t)
	rag.mu.Lock()
	rag.queued = 1 // dund has not got to it
	rag.mu.Unlock()
	f := filepath.Join(ws, "fresh.go")
	body := "package x\n\n// Zeppelin launches the walrus.\nfunc Zeppelin() {}\n"
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	h.noteTouch(f, true)
	out, msg := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "zeppelin walrus", "in": "code"})
	if msg != "" || !strings.Contains(out, "fresh.go:3-5 [1.00] (not yet indexed)") || !strings.Contains(out, "// Zeppelin launches") {
		t.Fatalf("%q %q", out, msg)
	}
	if strings.Index(out, "fresh.go") > strings.Index(out, "retry.go") {
		t.Errorf("fresh hit not first:\n%s", out)
	}
	// dund queued nothing: the file is current, no scan.
	rag.mu.Lock()
	rag.queued = 0
	rag.mu.Unlock()
	h.codeLink().indexFirst(ws, h.touchedFirst(ws))
	out, _ = ctlCall(t, h, h.control.token, "search", map[string]any{"query": "zeppelin walrus", "in": "code"})
	if strings.Contains(out, "not yet indexed") {
		t.Errorf("settled file still marked:\n%s", out)
	}
}

// The scan is bounded: files per search, bytes per file, one hit per file.
func TestSearch_NotYetIndexedBounded(t *testing.T) {
	parallel(t)
	h, rag, ws := searchHarness(t)
	rag.mu.Lock()
	rag.queued = 1
	rag.mu.Unlock()
	for i := 0; i < freshFilesMax+10; i++ {
		f := filepath.Join(ws, "f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".go")
		if err := os.WriteFile(f, []byte("walrus\nwalrus\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.noteTouch(f, true)
	}
	big := filepath.Join(ws, "big.go")
	if err := os.WriteFile(big, []byte(strings.Repeat("x\n", freshReadMax)+"walrus\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.noteTouch(big, true)
	out, _ := ctlCall(t, h, h.control.token, "search", map[string]any{"query": "walrus", "in": "code", "limit": "3"})
	if n := strings.Count(out, "(not yet indexed)"); n != 3 {
		t.Errorf("%d fresh hits, want the limit 3:\n%s", n, out)
	}
	if len(out) > searchBytes+100 {
		t.Errorf("%d bytes", len(out))
	}
	if hit, ok := bestWindow(big, []string{"walrus"}, 1); ok {
		t.Errorf("read past the byte bound: %+v", hit)
	}
}
