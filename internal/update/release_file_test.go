package update_test

import (
	"testing"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
)

// The real thing, read from the file: a published release reads as a
// release of its version (the pinned v0.22.0, as internal/testfixture
// fetched and verified it). An external test: testfixture imports update.
func TestOfFile_Release(t *testing.T) {
	if testing.Short() {
		t.Skip("reads a real release")
	}
	o, err := update.OfFile(testfixture.Release(t, "v0.22.0"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Kind != update.Release || o.Version != "v0.22.0" || o.Module != "github.com/iodesystems/dun" || o.CGO || o.SrcDir != "" {
		t.Errorf("release v0.22.0: %+v", o)
	}
	if s := o.String(); s != "release v0.22.0" {
		t.Errorf("release v0.22.0 says %q", s)
	}
}
