package buildinfo

import "testing"

// --version's first line after the version: the release name only when it
// is not the version (a final shipping an rc's bytes), then the commit.
// The version itself, the first word, is never changed.
func TestDetail(t *testing.T) {
	for _, c := range []struct{ release, version, commit, want string }{
		{"", "v0.27.0-rc.2", "", ""},
		{"", "v0.27.0-rc.2", "1a2b3c4d5e6f", " (built from g1a2b3c4)"},
		{"v0.27.0-rc.2", "v0.27.0-rc.2", "1a2b3c4d5e6f", " (built from g1a2b3c4)"},
		{"v0.27.0", "v0.27.0-rc.2", "1a2b3c4d5e6f", " (release v0.27.0, built from g1a2b3c4)"},
		{"v0.27.0", "v0.27.0-rc.2", "", " (release v0.27.0)"},
	} {
		if got := detail(c.release, c.version, c.commit); got != c.want {
			t.Errorf("detail(%q, %q, %q) = %q, want %q", c.release, c.version, c.commit, got, c.want)
		}
	}
}
