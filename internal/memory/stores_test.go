package memory

import (
	"slices"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

// A relink moves project.Stores: the directories notes and strategies are
// keyed by must be among them.
func TestStores_NameTheMemoryDirs(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	stores := project.Stores("p-1")
	for _, d := range []string{memoryDir("p-1"), strategiesDir("p-1")} {
		if !slices.Contains(stores, d) {
			t.Errorf("%s is not in project.Stores %v", d, stores)
		}
	}
}
