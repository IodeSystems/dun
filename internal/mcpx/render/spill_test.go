package render

import (
	"errors"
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
	out, err := Spill(res, dir, []string{filepath.Dir(dir)}, "t/ool", 10)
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
	again, _ := Spill(res, dir, []string{filepath.Dir(dir)}, "t/ool", 10)
	if again.Files[0].Path == out.Files[0].Path {
		t.Error("overwrote")
	}
	if _, err := Spill(res, "rel", []string{"/"}, "t", 0); err == nil {
		t.Error("relative out_dir taken")
	}
}

// out_dir must be inside a root: elsewhere, or by a symlink that leads
// out, is ErrOutside and writes nothing outside.
func TestSpill_Confined(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	res := Result{Content: []Block{{Type: "image", MimeType: "image/png", Data: "aGk="}}}
	if _, err := Spill(res, filepath.Join(outside, "x"), []string{root}, "t", 0); !errors.Is(err, ErrOutside) {
		t.Errorf("outside: %v", err)
	}
	if _, err := Spill(res, root+"/../"+filepath.Base(outside), []string{root}, "t", 0); !errors.Is(err, ErrOutside) {
		t.Errorf("dot-dot: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(root, "link"), filepath.Join(root, "link", "deep")} {
		if _, err := Spill(res, d, []string{root}, "t", 0); !errors.Is(err, ErrOutside) {
			t.Errorf("symlink %s: %v", d, err)
		}
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("written outside: %v", ents)
	}
	// A root that is itself a symlink, named by its target: inside.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if out, err := Spill(res, filepath.Join(root, "in"), []string{alias}, "t", 0); err != nil || len(out.Files) != 1 {
		t.Errorf("via alias: %v %+v", err, out.Files)
	}
}
