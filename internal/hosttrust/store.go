package hosttrust

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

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

// importLegacy seeds st with LegacyStoreFile's runs (trust's
// FileStore.Import: all or none, each keeping its Version), then renames
// the file to LegacyStoreFile+".imported" (kept, not deleted: the runs as
// they were, should the import be questioned). Import is idempotent: a
// retry after a crash between it and the rename (the store holds exactly
// these runs) answers nil. ErrConflict is a store that has moved on since
// (a run decided after the import): the old file is stale, and is renamed
// all the same.
func importLegacy(home string, st *trust.FileStore) error {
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
	if err := st.Import(context.Background(), rs); err != nil && !errors.Is(err, trust.ErrConflict) {
		return fmt.Errorf("%s: %w", LegacyStoreFile, err)
	}
	return os.Rename(p, p+".imported")
}

// ReadRuns are the runs as the gateway last saved them, newest first,
// read beside it (trust.OpenFileStoreReadOnly: no lock, so a running
// gateway is not disturbed): dun-acp trust status. None yet (the gateway
// never opened its store): an empty list. Drafts are the gateway's.
func ReadRuns(ctx context.Context, home string) ([]RunView, error) {
	st, err := trust.OpenFileStoreReadOnly(filepath.Join(home, StoreFile))
	if errors.Is(err, os.ErrNotExist) {
		return []RunView{}, nil
	}
	if err != nil {
		return nil, err
	}
	rs, err := st.List(ctx, trust.Filter{Kind: trust.KindRun})
	if err != nil {
		return nil, err
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Created.After(rs[j].Created) })
	out := make([]RunView, 0, len(rs))
	for _, r := range rs {
		out = append(out, view(r))
	}
	return out, nil
}
