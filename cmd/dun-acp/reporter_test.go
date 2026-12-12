package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReporter(t *testing.T) {
	dir := t.TempDir()
	if s, err := loadReporter(dir, ""); s != nil || err != nil {
		t.Fatalf("no config: %v %v (want none)", s, err)
	}
	if _, err := loadReporter(dir, filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("a named config that is not there")
	}
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(ReporterFile, `{"kind":"none"}`)
	if s, err := loadReporter(dir, ""); s != nil || err != nil {
		t.Fatalf("kind none: %v %v", s, err)
	}
	write("key", "aw4i_0123456789abcdef\n")
	write(ReporterFile, `{"kind":"aw4","url":"https://aw4.example","ingest_key_file":"key","label":"dun's tracker"}`)
	s, err := loadReporter(dir, "")
	if err != nil || s == nil || s.Name() != "aw4" || s.Label() != "dun's tracker" {
		t.Fatalf("aw4: %v %v", s, err)
	}
	if _, err := loadReporter(dir, write("bad.json", `{"kind":"jira"}`)); err == nil {
		t.Fatal("an unknown kind")
	}
}
