package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spill writes the payloads the spec names into out_dir and keeps the rest.
func TestSpill(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	res := Result{Content: []Block{
		{Type: "text", Text: "short"},
		{Type: "text", Text: strings.Repeat("x", 20)},
		{Type: "image", MimeType: "image/png", Data: "aGk="},
		{Type: "resource", Resource: &Resource{URI: "f://a", MimeType: "application/pdf", Blob: "aGk="}},
		{Type: "resource", Resource: &Resource{URI: "f://b", Text: "tiny"}},
		{Type: "mystery", Text: strings.Repeat("y", 20)},
	}}
	out, err := Spill(res, dir, "t/ool", 10)
	if err != nil {
		t.Fatal(err)
	}
	c := out.Content
	if c[0].Text != "short" || c[1].Text != "" || c[1].Path == "" || c[2].Data != "" || c[3].Resource.Blob != "" || c[3].Resource.Path == "" ||
		c[4].Resource.Text != "tiny" || c[5].Text == "" || res.Content[2].Data == "" {
		t.Fatalf("%+v", c)
	}
	if len(out.Files) != 3 || filepath.Base(out.Files[1].Path) != "t_ool-1.png" || out.Files[2].Mime != "application/pdf" || out.Files[1].Bytes != 2 {
		t.Fatalf("%+v", out.Files)
	}
	if b, _ := os.ReadFile(out.Files[1].Path); string(b) != "hi" {
		t.Errorf("%q", b)
	}
	// Never over a file: a second spill takes the next names.
	again, _ := Spill(res, dir, "t/ool", 10)
	if again.Files[0].Path == out.Files[0].Path {
		t.Error("overwrote")
	}
	if _, err := Spill(res, "rel", "t", 0); err == nil {
		t.Error("relative out_dir taken")
	}
}
