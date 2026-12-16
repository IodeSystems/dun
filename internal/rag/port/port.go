// Package port is rag.Backend in dun itself: a small port of raglit's
// spaces, ingest queue and processing, for plain text and Markdown only.
//
// Ported from raglit at commit 715238e (github.com/iodesystems/raglit):
//
//   - spaces: cmd/raglit/namespace.go's "<project>__<local>" names and
//     registry.go's one index per directory (rag.Space, Backend.space);
//   - queue: queue.go's durable ingest_jobs table, Enqueue's one-statement
//     insert-unless-pending dedupe, EnqueueMany's one transaction, the
//     one-statement claim, complete and fail (queue.go here);
//   - processing: worker.go's claim → run → done|error loop with Drain,
//     pipeline.go's stages (read → extract → fragment → embed → commit) and
//     its all-or-nothing commitDoc, stages.go's per-stage record (the stage
//     named in a job's error) (pipeline.go here).
//
// Left in raglit: OCR, figures, PDFs, email, audio, tagging, ACLs,
// attestations, the cross-index pool, lanes, LLM segmentation and model
// plumbing. Fragmenting is raglit's own OverlapFragments (the library dun
// already pins), and embedding is the Embedder interface, which
// *raglit.Embedder satisfies; with none a space is searched by text alone.
//
// One SQLite file per space (modernc.org/sqlite, with FTS5), at
// <root>/<owner>/<name>/rag.sqlite.
package port

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/iodesystems/dun/internal/rag"
)

// Embedder turns text into vectors: fragments as they are committed, and
// a query as it is searched. *raglit.Embedder has this method set.
type Embedder interface {
	EmbedDocs(ctx context.Context, texts []string) ([][]float32, error)
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

// Options configure the port. The zero value is text search only.
type Options struct {
	// Embedder, when set, gives every fragment a vector, and Search fuses a
	// vector ranking with the text one.
	Embedder Embedder
}

// File is a space's index file in its directory.
const File = "rag.sqlite"

// Backend is the port's rag.Backend over the spaces under one root.
type Backend struct {
	root string
	opt  Options

	mu     sync.Mutex
	spaces map[rag.Space]*space
	closed bool
}

var _ rag.Backend = (*Backend)(nil)

// space is one open index. mu serializes its writers: claim, commit and
// enqueue are each one statement or transaction, but a job's commit and
// its completion are kept together under it.
type space struct {
	db *sql.DB
	mu sync.Mutex
}

// Open serves the spaces under root. Nothing is opened until it is used.
func Open(root string, opt Options) (*Backend, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &Backend{root: root, opt: opt, spaces: map[rag.Space]*space{}}, nil
}

// space is sp's open index; create makes one. Without create a space not
// on disk is (nil, nil).
func (b *Backend) space(sp rag.Space, create bool) (*space, error) {
	if err := sp.Check(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, rag.ErrClosed
	}
	if s, ok := b.spaces[sp]; ok {
		return s, nil
	}
	p := filepath.Join(sp.Dir(b.root), File)
	if !create {
		if _, err := os.Stat(p); err != nil {
			return nil, nil
		}
	}
	db, err := openDB(p)
	if err != nil {
		return nil, fmt.Errorf("rag: open %s: %w", sp, err)
	}
	s := &space{db: db}
	b.spaces[sp] = s
	return s, nil
}

func (b *Backend) Spaces() ([]rag.Space, error) { return rag.SpacesUnder(b.root, File) }

func (b *Backend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	var errs []error
	for _, s := range b.spaces {
		s.mu.Lock()
		errs = append(errs, s.db.Close())
		s.mu.Unlock()
	}
	b.spaces = nil
	return errors.Join(errs...)
}
