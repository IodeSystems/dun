package dund

import (
	"os"
	"testing"
)

// ragRoot is a rag host's root for a test: a directory on /dev/shm (a
// tmpfs, where fsync costs nothing) when the box has one, else
// t.TempDir(). Opening a new index runs its schema and migrations, about
// 50 sqlite commits; each one fsyncs the index's WAL. On CI's runner the
// temp dir is on a starved SATA SSD (docs/notes/test-times.md "The
// runner's disk"), and the 130 fsyncs of TestRagCommandsOverTheSocket
// took 53-82 s there (0.9 s here). The tests check dund's rag commands,
// not sqlite's durability.
func ragRoot(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/dev/shm", "dund-rag-test-")
	if err != nil {
		return t.TempDir()
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}
