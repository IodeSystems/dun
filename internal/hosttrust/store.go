package hosttrust

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iodesystems/agentkit/trust"
)

// ErrStoreBusy: another process (a second gateway on this home, or dun-acp
// trust status while the gateway runs) holds the trust store's lock.
// errors.Is(err, trust.ErrStoreBusy) holds too.
var ErrStoreBusy = errors.New("another gateway has this home's trust store open")

// openStore is the runs' Store: trust.NewFileStore on StoreFile (every
// change saved before it returns; one process per file, by a flock held
// until Close). Runs kept by dun's own store before it (LegacyStoreFile,
// a JSON list) are imported once.
func openStore(home string) (*trust.FileStore, error) {
	st, err := trust.NewFileStore(filepath.Join(home, StoreFile))
	if errors.Is(err, trust.ErrStoreBusy) {
		return nil, fmt.Errorf("%w (%w)", ErrStoreBusy, err)
	}
	if err != nil {
		return nil, err
	}
	if err := importLegacy(home, st); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

// importLegacy moves LegacyStoreFile's runs into st, then renames the file
// (an import cut short is done again: a run already there is skipped).
func importLegacy(home string, st trust.Store) error {
	p := filepath.Join(home, LegacyStoreFile)
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var rs []trust.Request
	if err := json.Unmarshal(b, &rs); err != nil {
		return fmt.Errorf("%s: %w", LegacyStoreFile, err)
	}
	ctx := context.Background()
	for _, r := range rs {
		if _, err := st.Get(ctx, r.ID); err == nil {
			continue
		}
		if err := st.CreateIf(ctx, r, nil); err != nil {
			return fmt.Errorf("%s: %s: %w", LegacyStoreFile, r.ID, err)
		}
	}
	return os.Rename(p, p+".imported")
}
