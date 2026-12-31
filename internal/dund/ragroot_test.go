package dund

import (
	"testing"

	"github.com/iodesystems/dun/internal/testfixture"
)

// ragRoot is a rag host's root for a test: testfixture.ShmDir, a tmpfs
// where fsync costs nothing. Opening a new index runs its schema and
// migrations, about 50 sqlite commits; each one fsyncs the index's WAL.
// On CI's runner the temp dir is on a starved SATA SSD
// (docs/notes/test-times.md "The runner's disk"), and the 130 fsyncs of
// TestRagCommandsOverTheSocket took 53-82 s there (0.9 s here). The tests
// check dund's rag commands, not sqlite's durability.
func ragRoot(t *testing.T) string {
	t.Helper()
	return testfixture.ShmDir(t)
}
