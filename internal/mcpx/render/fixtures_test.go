package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Every wire case's reply exits as the case says: an error reply by its
// code (ExitCode), an mcp.call result by Render. A block the server spilled
// is labelled from the result's files; render writes nothing for it.
func TestFixtureExits(t *testing.T) {
	paths, _ := filepath.Glob("../testdata/calls/*.json")
	if len(paths) == 0 {
		t.Fatal("no fixtures")
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Request *protocol.Request `json:"request"`
			Reply   *protocol.Reply   `json:"reply"`
			Exit    int               `json:"exit"`
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		name := filepath.Base(p)
		if c.Reply == nil {
			if got := ExitCode(ErrNoSocket); got != c.Exit {
				t.Errorf("%s: no socket exits %d, want %d", name, got, c.Exit)
			}
			continue
		}
		if c.Reply.Error != nil {
			if got := ExitCode(c.Reply.Error); got != c.Exit {
				t.Errorf("%s: %s exits %d, want %d", name, c.Reply.Error.Code, got, c.Exit)
			}
			continue
		}
		if c.Request.Method != protocol.MethodCall {
			continue
		}
		var res Result
		if err := json.Unmarshal(c.Reply.Result, &res); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		dir := t.TempDir()
		o := Options{Tool: "t", OutDir: dir}
		out, err := Render(res, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Code != c.Exit {
			t.Errorf("%s: exits %d, want %d", name, out.Code, c.Exit)
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 0 && len(res.Files) > 0 {
			t.Errorf("%s: render wrote %d files for blocks the server spilled", name, len(ents))
		}
		for _, f := range res.Files {
			if !strings.Contains(out.Stdout+out.Stderr, "→ "+f.Path+"]") {
				t.Errorf("%s: %s not labelled in %q", name, f.Path, out.Stdout)
			}
		}
		o.JSON = true
		js, err := Render(res, o)
		if err != nil {
			t.Fatal(err)
		}
		var back Result
		if err := json.Unmarshal([]byte(js.Stdout), &back); err != nil || back.Hash != res.Hash || back.IsError != res.IsError || back.Stale != res.Stale {
			t.Errorf("%s: json output is not the wire result: %v %s", name, err, js.Stdout)
		}
	}
}

func TestServerSpilledLabel(t *testing.T) {
	res := Result{
		Content: []Block{{Type: "image", MimeType: "image/png", Path: "/w/o/s-1.png"}, {Type: "text", Path: "/w/o/s-2.txt"}},
		Files:   []File{{Path: "/w/o/s-1.png", Mime: "image/png", Bytes: 2048}},
	}
	out, err := Render(res, Options{Tool: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Stdout != "[image image/png 2KB → /w/o/s-1.png]\n[text → /w/o/s-2.txt]\n" {
		t.Fatalf("%q", out.Stdout)
	}
}

func TestUnknownBlockFieldsPassThrough(t *testing.T) {
	var res Result
	if err := json.Unmarshal([]byte(`{"content":[{"type":"text","text":"a","annotations":{"audience":["user"]}},{"type":"widget","x":1}],"is_error":false,"hash":"h"}`), &res); err != nil {
		t.Fatal(err)
	}
	out, err := Render(res, Options{Tool: "w", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Stdout, `"annotations":{"audience":["user"]}`) || !strings.Contains(out.Stdout, `{"type":"widget","x":1}`) {
		t.Fatal(out.Stdout)
	}
}
