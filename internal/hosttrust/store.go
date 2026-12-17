package hosttrust

import (
	"context"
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
// until Close).
func openStore(home string) (*trust.FileStore, error) {
	st, err := trust.NewFileStore(filepath.Join(home, StoreFile))
	if errors.Is(err, trust.ErrStoreBusy) {
		return nil, fmt.Errorf("%w (%w)", ErrStoreBusy, err)
	}
	if err != nil {
		return nil, err
	}
	return st, nil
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
