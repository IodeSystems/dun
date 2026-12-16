// Package delegate is rag.Backend handed to raglit: each space is a raglit
// Home (raglit.OpenHome) and every call is raglit's own (Store.Enqueue,
// NewWorker(...).Drain, Store.Jobs, Store.SearchFiltered or
// HybridSearchFiltered, Store.RemoveDocument), the pinned library
// internal/ragd hosts in dund.
//
// It is the library and not ragd.Host because a Host keeps a fixed set of
// indexes per project (code, docs, memories, ...) with dund's caps, meters
// and sources around them; a space is any name on its owner. Nothing here
// replaces or changes ragd.
package delegate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/raglit"

	"github.com/iodesystems/dun/internal/rag"
)

// Options configure the raglit backend. The zero value is FTS only,
// offline: no model is called.
type Options struct {
	// Models are the worker's model roles (raglit.Models). Zero: none.
	// Its Channels, the per-model admission limits, are made when nil.
	Models raglit.Models
	// Embedder embeds fragments and queries; nil searches by text only.
	Embedder *raglit.Embedder
}

// Backend is a rag.Backend over raglit indexes under one root.
type Backend struct {
	root string
	opt  Options

	mu     sync.Mutex
	stores map[rag.Space]*raglit.Store
	closed bool
}

var _ rag.Backend = (*Backend)(nil)

// Open serves the spaces under root. Nothing is opened until it is used.
func Open(root string, opt Options) (*Backend, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	if opt.Models.Channels == nil {
		opt.Models.Channels = raglit.NewChannels()
	}
	return &Backend{root: root, opt: opt, stores: map[rag.Space]*raglit.Store{}}, nil
}

// indexFile is raglit's index file in a Home (Home.IndexPath).
var indexFile = filepath.Base(raglit.Home("x").IndexPath())

// store is the space's open index; create opens a new one. Without create a
// space not on disk is (nil, nil).
func (b *Backend) store(sp rag.Space, create bool) (*raglit.Store, error) {
	if err := sp.Check(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, rag.ErrClosed
	}
	if st, ok := b.stores[sp]; ok {
		return st, nil
	}
	home := raglit.Home(sp.Dir(b.root))
	if !create {
		if _, err := os.Stat(home.IndexPath()); err != nil {
			return nil, nil
		}
	}
	st, err := raglit.OpenHome(home)
	if err != nil {
		return nil, fmt.Errorf("rag: open %s: %w", sp, err)
	}
	st.SetEmbedder(b.opt.Embedder)
	b.stores[sp] = st
	return st, nil
}

func (b *Backend) Spaces() ([]rag.Space, error) { return rag.SpacesUnder(b.root, indexFile) }

// url is the job URL raglit reads a doc from; path is its inverse.
func url(p string) string { return "file://" + filepath.Clean(p) }

func path(u string) string { return strings.TrimPrefix(u, "file://") }

func (b *Backend) Enqueue(sp rag.Space, docs ...rag.Doc) ([]int64, error) {
	items := make([]raglit.EnqueueItem, len(docs))
	for i, d := range docs {
		if err := rag.CheckDoc(d); err != nil {
			return nil, err
		}
		items[i] = raglit.EnqueueItem{URL: url(d.Path), Title: d.Title}
	}
	st, err := b.store(sp, true)
	if err != nil {
		return nil, err
	}
	res, err := st.EnqueueMany(items)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(res))
	for i, r := range res {
		if r.Err != nil {
			return nil, r.Err
		}
		ids[i] = r.ID
	}
	return ids, nil
}

func (b *Backend) Process(ctx context.Context, sp rag.Space) (int, error) {
	st, err := b.store(sp, false)
	if err != nil || st == nil {
		return 0, err
	}
	return raglit.NewWorker(st, b.opt.Models, nil).Drain(ctx)
}

func (b *Backend) Jobs(sp rag.Space, limit int) ([]rag.Job, error) {
	st, err := b.store(sp, false)
	if err != nil || st == nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	js, err := st.Jobs("", limit)
	if err != nil {
		return nil, err
	}
	out := make([]rag.Job, len(js))
	for i, j := range js {
		out[i] = rag.Job{ID: j.ID, Path: path(j.URL), Title: j.Title, State: rag.State(j.State),
			Error: j.Error, Fragments: j.Fragments}
	}
	return out, nil
}

func (b *Backend) Search(ctx context.Context, sp rag.Space, query string, limit int) ([]rag.Hit, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("rag: an empty query")
	}
	st, err := b.store(sp, false)
	if err != nil || st == nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	var hits []raglit.Hit
	if b.opt.Embedder != nil {
		hits, err = st.HybridSearchFiltered(ctx, query, raglit.SearchFilter{}, limit)
	} else {
		hits, err = st.SearchFiltered(query, raglit.SearchFilter{}, limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]rag.Hit, len(hits))
	for i, h := range hits {
		out[i] = rag.Hit{Path: path(h.Path), Title: h.Title, Text: h.Text, Score: h.Score}
	}
	return out, nil
}

func (b *Backend) Forget(sp rag.Space, p string) (bool, error) {
	st, err := b.store(sp, false)
	if err != nil || st == nil {
		return false, err
	}
	ds, err := st.Documents()
	if err != nil {
		return false, err
	}
	for _, d := range ds {
		if path(d.Path) == filepath.Clean(p) {
			return true, st.RemoveDocument(d.Path, false)
		}
	}
	return false, nil
}

func (b *Backend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	var errs []error
	for _, st := range b.stores {
		errs = append(errs, st.Close())
	}
	b.stores = nil
	return errors.Join(errs...)
}
