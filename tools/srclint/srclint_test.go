// Package srclint holds the rules over the whole source tree that would
// otherwise sit in one package's tests: a rule that reads every file
// depends on every file, so it runs on any Go change
// (tools/test-changed.sh's list of tree checks), and here its test binary
// is small. cmd/dun's walk for download paths was there until 8cbddd8d, a
// comment in tools/mkmanifest, landed red for the full suite: the smoke had
// not run cmd/dun (docs/notes/test-times.md "Tests that read the tree").
package srclint

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No non-release source file names a download location (owner: only
// release builds have the download paths), except the release manifest's
// URL in release/key.go, which a source build reads only on an explicit
// /upgrade --channel=release (Carl 2026-11-10, docs/decisions.md). The
// dev build's own data (no key, no pinned tools) is cmd/dun's
// TestDevBuildHasNoReleaseData.
func TestNoDownloadPathsOutsideReleaseFiles(t *testing.T) {
	root := "../.."
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".claude" || d.Name() == "node_modules" || d.Name() == "tmp") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(b, []byte("//go:build release\n")) || filepath.ToSlash(p) == "../../release/key.go" {
			return nil
		}
		for _, s := range []string{"releases/download", "releases/latest"} {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("%s names %q outside a release-tagged file", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
