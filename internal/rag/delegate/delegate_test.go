package delegate

import (
	"testing"

	"github.com/iodesystems/dun/internal/rag"
	"github.com/iodesystems/dun/internal/rag/ragtest"
)

// The raglit library is linked in, not spawned: the contract runs here
// with no fixture to build or skip.
func TestContract(t *testing.T) {
	ragtest.Run(t, func(t *testing.T, root string) rag.Backend {
		b, err := Open(root, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
}
