package hosttrust

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	"github.com/iodesystems/agentkit/trust"
)

// fileStore is trust's MemStore kept in a file after every change, so a
// gateway restart (a granted folder restarts it) keeps the runs, pending
// and done. trust has no file Store of its own yet (an agentkit gap:
// docs/dun-acp.md "Trust: the one elevation"); the locking and the
// compare-and-swap are MemStore's, the file is written under mu after
// each.
type fileStore struct {
	mu   sync.Mutex
	path string
	mem  *trust.MemStore
}

func openFileStore(path string) (*fileStore, error) {
	s := &fileStore{path: path, mem: trust.NewMemStore()}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var rs []trust.Request
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, err
	}
	for _, r := range rs {
		if err := s.mem.CreateIf(context.Background(), r, nil); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *fileStore) save(ctx context.Context) error {
	rs, err := s.mem.List(ctx, trust.Filter{})
	if err != nil {
		return err
	}
	return writeJSON(s.path, rs)
}

func (s *fileStore) CreateIf(ctx context.Context, r trust.Request, check func([]trust.Request) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.mem.CreateIf(ctx, r, check); err != nil {
		return err
	}
	return s.save(ctx)
}

func (s *fileStore) Get(ctx context.Context, id string) (trust.Request, error) {
	return s.mem.Get(ctx, id)
}

func (s *fileStore) Update(ctx context.Context, id string, f func(*trust.Request) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.mem.Update(ctx, id, f); err != nil {
		return err
	}
	return s.save(ctx)
}

func (s *fileStore) List(ctx context.Context, f trust.Filter) ([]trust.Request, error) {
	return s.mem.List(ctx, f)
}

func (s *fileStore) DeleteMany(ctx context.Context, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.mem.DeleteMany(ctx, ids); err != nil {
		return err
	}
	return s.save(ctx)
}
