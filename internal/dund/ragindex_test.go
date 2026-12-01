package dund

import (
	"slices"
	"testing"
)

func TestIntersectPaths_KeepsCallerOrderAndDropsOthers(t *testing.T) {
	files := []string{"/w/a.go", "/w/b.go", "/w/c.md"}
	got := intersectPaths(files, []string{"/w/c.md", "rel.go", "/w/x.go", "/w/a.go", "/w/c.md"})
	if want := []string{"/w/c.md", "/w/a.go"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}
