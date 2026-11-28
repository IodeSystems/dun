package render

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func opts(t *testing.T) Options {
	return Options{Tool: "shot", OutDir: filepath.Join(t.TempDir(), "out")}
}

func TestTextBlocksJoined(t *testing.T) {
	out, err := Render(Result{Content: []Block{{Type: "text", Text: "a"}, {Type: "text", Text: "b"}}}, opts(t))
	if err != nil || out.Stdout != "a\nb\n" || out.Code != 0 || out.Stderr != "" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestImageAudioSpill(t *testing.T) {
	o := opts(t)
	out, err := Render(Result{Content: []Block{
		{Type: "image", Data: b64("PNGDATA"), MimeType: "image/png"},
		{Type: "audio", Data: b64("WAV"), MimeType: "audio/wav"},
	}}, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 2 || !strings.HasSuffix(out.Files[0].Path, "shot-1.png") || !strings.HasSuffix(out.Files[1].Path, "shot-1.wav") {
		t.Fatalf("%+v", out.Files)
	}
	want := fmt.Sprintf("[image image/png 7B → %s]\n[audio audio/wav 3B → %s]\n", out.Files[0].Path, out.Files[1].Path)
	if out.Stdout != want {
		t.Fatalf("got %q want %q", out.Stdout, want)
	}
	st, _ := os.Stat(out.Files[0].Path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if d, _ := os.ReadFile(out.Files[0].Path); string(d) != "PNGDATA" {
		t.Fatal("content")
	}
}

func TestResources(t *testing.T) {
	out, err := Render(Result{Content: []Block{
		{Type: "resource", Resource: &Resource{URI: "file:///a", MimeType: "text/plain", Text: "inline"}},
		{Type: "resource", Resource: &Resource{URI: "file:///b.pdf", MimeType: "application/pdf", Blob: b64("%PDF")}},
		{Type: "resource_link", URI: "https://x/y", MimeType: "text/html"},
	}}, opts(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Stdout, "inline\n") || !strings.Contains(out.Stdout, "[resource file:///b.pdf application/pdf 4B → ") ||
		!strings.Contains(out.Stdout, ".pdf]") || !strings.Contains(out.Stdout, "[resource_link https://x/y text/html]") {
		t.Fatalf("%q", out.Stdout)
	}
}

func TestThresholdSpill(t *testing.T) {
	o := opts(t)
	o.Threshold = 10
	out, err := Render(Result{Content: []Block{{Type: "text", Text: strings.Repeat("x", 11)}, {Type: "text", Text: "short"}}}, o)
	if err != nil || len(out.Files) != 1 || out.Files[0].Bytes != 11 {
		t.Fatalf("%+v %v", out, err)
	}
	if !strings.HasPrefix(out.Stdout, "[text text/plain 11B → ") || !strings.HasSuffix(out.Stdout, "short\n") {
		t.Fatalf("%q", out.Stdout)
	}
}

func TestStructuredContent(t *testing.T) {
	sc := json.RawMessage("{ \"a\": 1,\n \"b\": [1, 2] }")
	out, _ := Render(Result{StructuredContent: sc}, opts(t))
	if out.Stdout != "{\"a\":1,\"b\":[1,2]}\n" {
		t.Fatalf("%q", out.Stdout)
	}
	out, _ = Render(Result{Content: []Block{{Type: "text", Text: "hi"}}, StructuredContent: sc}, opts(t))
	if out.Stdout != "hi\n" {
		t.Fatalf("%q", out.Stdout)
	}
}

func TestIsError(t *testing.T) {
	out, err := Render(Result{IsError: true, Content: []Block{{Type: "text", Text: "boom"}}}, opts(t))
	if err != nil || out.Code != 1 || out.Stderr != "boom\n" || out.Stdout != "" {
		t.Fatalf("%+v %v", out, err)
	}
	out, _ = Render(Result{IsError: true}, opts(t))
	if out.Stderr != "tool error\n" {
		t.Fatalf("%q", out.Stderr)
	}
}

func TestJSONMode(t *testing.T) {
	o := opts(t)
	o.JSON = true
	out, err := Render(Result{Content: []Block{
		{Type: "text", Text: "t <&>"},
		{Type: "image", Data: b64("IMG"), MimeType: "image/png"},
	}, StructuredContent: json.RawMessage(`{"k":1}`)}, o)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Content []map[string]any `json:"content"`
		SC      map[string]any   `json:"structuredContent"`
		Files   []File           `json:"files"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &got); err != nil {
		t.Fatal(err, out.Stdout)
	}
	if _, has := got.Content[1]["data"]; has || got.Content[1]["path"] != out.Files[0].Path || got.Content[0]["text"] != "t <&>" || got.SC["k"] != float64(1) || len(got.Files) != 1 {
		t.Fatalf("%s", out.Stdout)
	}
	if strings.Contains(out.Stdout, "\\u003c") {
		t.Fatal("html escaped")
	}
}

func TestJSONModeIsError(t *testing.T) {
	o := opts(t)
	o.JSON = true
	out, _ := Render(Result{IsError: true, Content: []Block{{Type: "text", Text: "bad"}}}, o)
	if out.Code != 1 || out.Stderr != "bad\n" || !strings.Contains(out.Stdout, `"isError":true`) {
		t.Fatalf("%+v", out)
	}
}

func TestCollisions(t *testing.T) {
	o := opts(t)
	res := Result{Content: []Block{{Type: "image", Data: b64("a"), MimeType: "image/png"}}}
	var paths []string
	for i := 0; i < 3; i++ {
		out, err := Render(res, o)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.Base(out.Files[0].Path))
	}
	if strings.Join(paths, ",") != "shot-1.png,shot-2.png,shot-3.png" {
		t.Fatal(paths)
	}
}

func TestPathTricks(t *testing.T) {
	o := opts(t)
	o.Tool = "../../etc/passwd"
	out, err := Render(Result{Content: []Block{{Type: "image", Data: b64("a"), MimeType: "image/../../x; q=1"}}}, o)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(out.Files[0].Path) != o.OutDir {
		t.Fatal(out.Files[0].Path)
	}
	if got := filepath.Base(out.Files[0].Path); strings.ContainsAny(got, "/\\") || !strings.HasPrefix(got, "______etc_passwd-1") {
		t.Fatal(got)
	}
}

func TestOversizedAndBadBase64(t *testing.T) {
	o := opts(t)
	o.MaxBytes = 8
	_, err := Render(Result{Content: []Block{{Type: "image", Data: b64(strings.Repeat("x", 100)), MimeType: "image/png"}}}, o)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatal(err)
	}
	o.MaxBytes = 0
	_, err = Render(Result{Content: []Block{{Type: "image", Data: "!!!not base64", MimeType: "image/png"}}}, o)
	if err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(o.OutDir); len(ents) != 0 {
		t.Fatal("files written on failure")
	}
}

func TestNoOutDir(t *testing.T) {
	_, err := Render(Result{Content: []Block{{Type: "image", Data: b64("a"), MimeType: "image/png"}}}, Options{Tool: "x"})
	if err == nil {
		t.Fatal("want error")
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0}, {errors.New("x"), 1}, {ErrToolError, 1}, {Usagef("bad %d", 1), 2},
		{fmt.Errorf("wrap: %w", ErrNeedsLogin), 3}, {fmt.Errorf("wrap: %w", ErrNoSocket), 4},
	}
	for _, c := range cases {
		if got := ExitCode(c.err); got != c.want {
			t.Errorf("%v: %d want %d", c.err, got, c.want)
		}
	}
}
