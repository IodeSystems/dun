package harness

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestPolyCacheEnv(t *testing.T) {
	parallel(t)
	ok := func() (string, error) { return "/home/u/.cache", nil }
	none := func() (string, error) { return "", errors.New("neither $XDG_CACHE_HOME nor $HOME are defined") }
	home := t.TempDir()

	// dun has a user cache dir, so the child does too: nothing added.
	if got := polyCacheEnv(nil, ok, home); got != nil {
		t.Errorf("with a user cache dir: %q, want nothing", got)
	}
	// None: the child is pointed at $DUN_HOME/cache, never the workspace.
	want := "XDG_CACHE_HOME=" + filepath.Join(home, "cache")
	if got := polyCacheEnv([]string{"A=1"}, none, home); !slices.Equal(got, []string{want}) {
		t.Errorf("with no user cache dir: %q, want %q", got, want)
	}
	// The spec's own choice stands.
	for _, kv := range []string{"XDG_CACHE_HOME=/x", "HOME=/h"} {
		if got := polyCacheEnv([]string{kv}, none, home); got != nil {
			t.Errorf("spec sets %s: %q, want nothing", kv, got)
		}
	}
	// A relative DUN_HOME would resolve against the cwd (the workspace).
	if got := polyCacheEnv(nil, none, ".dun"); got != nil {
		t.Errorf("relative dun home: %q, want nothing", got)
	}
}
