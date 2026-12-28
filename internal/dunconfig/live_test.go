package dunconfig

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func agentsMaxOf(c DunConfig) int { return c.Nudges["agents"].Knobs["max"] }

// Live sees an edit on its next Config; a broken file, a file turned into
// a directory, and an empty file keep the last good config; a missing
// file is no config.
func TestLive_Rereads(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	p := filepath.Join(t.TempDir(), "config.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"model":"m","nudges":{"agents":{"max":2}}}`)
	l := NewLiveEvery(p, LoadConfigFile(p), 0)
	if got := agentsMaxOf(l.Config()); got != 2 {
		t.Fatalf("start: agents.max %d, want 2", got)
	}
	write(`{"model":"m","nudges":{"agents":{"max":5}},"x":1}`)
	if got := agentsMaxOf(l.Config()); got != 5 {
		t.Fatalf("after edit: agents.max %d, want 5", got)
	}
	if l.Config().Model != "m" {
		t.Fatalf("the whole file is read: %+v", l.Config())
	}
	write(`{"model":"m","nudges":{"agents":{"max":7}`) // cut short
	if got := agentsMaxOf(l.Config()); got != 5 {
		t.Fatalf("broken file: agents.max %d, want the last good 5", got)
	}
	write(``)
	if got := agentsMaxOf(l.Config()); got != 5 {
		t.Fatalf("empty file: agents.max %d, want the last good 5", got)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil { // stat works, read fails
		t.Fatal(err)
	}
	if got := agentsMaxOf(l.Config()); got != 5 {
		t.Fatalf("unreadable file: agents.max %d, want the last good 5", got)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if got := agentsMaxOf(l.Config()); got != 0 {
		t.Fatalf("missing file: agents.max %d, want none", got)
	}
	write(`{"nudges":{"agents":{"max":3}}}`)
	if got := agentsMaxOf(l.Config()); got != 3 {
		t.Fatalf("after the file is back: agents.max %d, want 3", got)
	}
}

// The first Config rereads: an edit between the caller's load and NewLive
// is seen.
func TestLive_FirstConfigRereads(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"nudges":{"agents":{"max":4}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewLive(p, DunConfig{})
	if got := agentsMaxOf(l.Config()); got != 4 {
		t.Fatalf("agents.max %d, want 4", got)
	}
}

// Config and a writer race-free (go test -race).
func TestLive_ConcurrentReaders(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"nudges":{"agents":{"max":1}}}`), 0o600)
	l := NewLiveEvery(p, DunConfig{}, 0)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				_ = agentsMaxOf(l.Config())
			}
		}()
	}
	for i := range 50 {
		os.WriteFile(p, []byte(`{"nudges":{"agents":{"max":`+string(rune('1'+i%9))+`}}}`), 0o600)
	}
	wg.Wait()
}

// BenchmarkLiveConfig is Config's cost: a clock read and an atomic load
// between stats (Default), and a stat on every call (StatEach).
func BenchmarkLiveConfig(b *testing.B) {
	b.Setenv("DUN_HOME", b.TempDir())
	p := filepath.Join(b.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"nudges":{"agents":{"max":2}}}`), 0o600)
	for _, c := range []struct {
		name string
		l    *Live
	}{{"Default", NewLive(p, DunConfig{})}, {"StatEach", NewLiveEvery(p, DunConfig{}, 0)}} {
		b.Run(c.name, func(b *testing.B) {
			c.l.Config()
			for b.Loop() {
				c.l.Config()
			}
		})
	}
}
