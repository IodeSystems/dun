// Package rag is retrieval as a small interface a system's hosts can serve:
// named spaces, a durable ingest queue, the processing that drains it, and a
// query (aw4 i_1m9zsz14f2en8y9cd72xqg; docs/rag.md "A rag interface, two
// backends").
//
// Two backends are behind Backend:
//
//   - internal/rag/port, a small port of raglit's spaces, queue and
//     processing into dun (plain text and Markdown only);
//   - internal/rag/delegate, which hands the same calls to raglit's engine,
//     the pinned tool dun already runs (internal/ragd uses the same library).
//
// The interface holds only what both can do. Contract tests for it are in
// internal/rag/ragtest, and each backend's tests run them.
//
// Nothing in dun calls this package yet: internal/ragd and internal/raglit
// are unchanged and remain what dund and the desk use.
package rag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Space names one index on a host: Owner is the host that keeps it (a
// system's hosts own spaces) and Name the index's name on that host. It is
// raglit's "<project>__<local>" namespace (raglit cmd/raglit/namespace.go)
// with the host as the namespace.
type Space struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// sep is raglit's namespace separator (namespace.go nsSep).
const sep = "__"

// String is "<owner>__<name>".
func (s Space) String() string { return s.Owner + sep + s.Name }

// ParseSpace reads "<owner>__<name>".
func ParseSpace(s string) (Space, error) {
	owner, name, ok := strings.Cut(s, sep)
	if !ok {
		return Space{}, fmt.Errorf("rag: %q is not <owner>__<name>", s)
	}
	sp := Space{Owner: owner, Name: name}
	return sp, sp.Check()
}

// Check refuses a space whose owner or name is not a slug: lower-case
// letters, digits, '-', '_' and '.', not starting with '.', at most 64, and
// no "__" (the separator).
func (s Space) Check() error {
	for _, p := range []struct{ what, v string }{{"owner", s.Owner}, {"name", s.Name}} {
		if err := checkSlug(p.v); err != nil {
			return fmt.Errorf("rag: space %s %w", p.what, err)
		}
	}
	return nil
}

func checkSlug(v string) error {
	if v == "" || v[0] == '.' || len(v) > 64 || strings.Contains(v, sep) {
		return fmt.Errorf("%q is not a slug", v)
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return fmt.Errorf("%q is not a slug (a-z, 0-9, - _ .)", v)
		}
	}
	return nil
}

// Dir is the space's directory under root: <root>/<owner>/<name>. Both
// backends keep one index per directory, as raglit keeps one Home per index.
func (s Space) Dir(root string) string { return filepath.Join(root, s.Owner, s.Name) }

// Doc is one source to ingest: a local file, by absolute path. A path is
// the document's identity in its space; enqueueing it again re-reads it.
type Doc struct {
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
}

// CheckDoc refuses a doc that is not an absolute path to a regular file.
func CheckDoc(d Doc) error {
	if !filepath.IsAbs(d.Path) {
		return fmt.Errorf("rag: %q is not an absolute path", d.Path)
	}
	fi, err := os.Stat(d.Path)
	if err != nil {
		return fmt.Errorf("rag: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("rag: %s is not a file", d.Path)
	}
	return nil
}

// State is a job's place in the queue: pending → running → done | error.
type State string

const (
	Pending State = "pending"
	Running State = "running"
	Done    State = "done"
	Error   State = "error"
)

// Job is one queued ingest of a Doc.
type Job struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Title     string `json:"title,omitempty"`
	State     State  `json:"state"`
	Error     string `json:"error,omitempty"`
	Fragments int    `json:"fragments"`
}

// Hit is one search result: a fragment of a document. Score orders hits
// within one answer; it is not comparable across backends.
type Hit struct {
	Path  string  `json:"path"`
	Title string  `json:"title,omitempty"`
	Text  string  `json:"text"`
	Score float64 `json:"score"`
}

// ErrClosed is returned by a call on a closed Backend.
var ErrClosed = errors.New("rag: closed")

// Backend is a host's retrieval: its spaces, their queues, and search.
//
// A space is made by its first Enqueue. Search, Jobs and Forget on a space
// that does not exist answer empty and make nothing. Enqueue is durable:
// a pending job survives Close and is there when the root is opened again.
// Enqueueing a path a pending or running job already covers returns that
// job's id (raglit queue.go's dedupe); a path whose job is done is queued
// again. Process works the space's queue on the caller's goroutine until it
// is empty and says how many jobs it ran; a document that cannot be read
// fails its job (State Error), not the call.
type Backend interface {
	Spaces() ([]Space, error)
	Enqueue(sp Space, docs ...Doc) ([]int64, error)
	Process(ctx context.Context, sp Space) (int, error)
	// Jobs is the space's jobs, newest first, at most limit (≤ 0: 20).
	Jobs(sp Space, limit int) ([]Job, error)
	// Search is the space's best fragments for query, at most limit (≤ 0: 10).
	Search(ctx context.Context, sp Space, query string, limit int) ([]Hit, error)
	// Forget drops a document from the space; false when it was not there.
	Forget(sp Space, path string) (bool, error)
	Close() error
}

// SpacesUnder is the spaces under root whose directory holds file (each
// backend's index file), sorted by owner then name. A root that does not
// exist has none.
func SpacesUnder(root, file string) ([]Space, error) {
	owners, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Space
	for _, o := range owners {
		if !o.IsDir() {
			continue
		}
		names, err := os.ReadDir(filepath.Join(root, o.Name()))
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			sp := Space{Owner: o.Name(), Name: n.Name()}
			if !n.IsDir() || sp.Check() != nil {
				continue
			}
			if _, err := os.Stat(filepath.Join(sp.Dir(root), file)); err == nil {
				out = append(out, sp)
			}
		}
	}
	return out, nil
}
