package port

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/raglit"

	"github.com/iodesystems/dun/internal/rag"
)

// Processing (raglit worker.go and pipeline.go): claim a pending job, run
// it through the stages, then commit its fragments and finish the job in
// one transaction, so search never sees half a document. A document that
// cannot be read fails its job and the next is claimed; only a database
// failure stops Process.

// unit is one job in flight through the stages.
type unit struct {
	job   *job
	data  []byte
	hash  string
	text  string
	title string
	frags []raglit.OffsetFrag
	vecs  [][]float32
	// unchanged: the space already holds these bytes under this title, and
	// the rest of the stages are skipped (raglit's "unchanged" fast path).
	unchanged bool
	kept      int // the fragments already held, when unchanged
}

// stage is one step of the pipeline (raglit stages.go). A failing stage
// names itself in the job's error.
type stage struct {
	name string
	run  func(ctx context.Context, s *space, u *unit) error
}

func (b *Backend) stages() []stage {
	return []stage{
		{"read", read},
		{"extract", extract},
		{"fragment", fragment},
		{"embed", b.embed},
	}
}

// Process works sp's queue until no job is pending.
func (b *Backend) Process(ctx context.Context, sp rag.Space) (int, error) {
	s, err := b.space(sp, false)
	if err != nil || s == nil {
		return 0, err
	}
	n := 0
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		s.mu.Lock()
		j, err := s.claim()
		s.mu.Unlock()
		if err != nil {
			return n, err
		}
		if j == nil {
			return n, nil
		}
		if err := b.run(ctx, s, j); err != nil {
			return n, err
		}
		n++
	}
}

// run takes one claimed job through the stages and finishes it. A job cut
// off by ctx goes back to pending for the next Process.
func (b *Backend) run(ctx context.Context, s *space, j *job) error {
	u := &unit{job: j}
	var jobErr error
	for _, st := range b.stages() {
		if u.unchanged {
			break
		}
		if err := st.run(ctx, s, u); err != nil {
			jobErr = fmt.Errorf("%s: %w", st.name, err)
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if jobErr != nil && ctx.Err() != nil {
		return errors.Join(s.requeue(j.id), ctx.Err())
	}
	if jobErr != nil {
		return finish(s.db, j.id, 0, jobErr)
	}
	if u.unchanged {
		return finish(s.db, j.id, u.kept, nil)
	}
	return s.commit(u)
}

// read takes the source's bytes and their hash, and notices when the space
// already holds exactly them.
func read(_ context.Context, s *space, u *unit) error {
	data, err := os.ReadFile(u.job.path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	u.data, u.hash = data, hex.EncodeToString(sum[:])
	u.title = u.job.title
	if u.title == "" {
		u.title = filepath.Base(u.job.path)
	}
	var hash, title string
	err = s.db.QueryRow(`SELECT d.content_hash, d.title, (SELECT COUNT(*) FROM fragments f WHERE f.doc_id = d.id)
		FROM documents d WHERE d.path = ?`, u.job.path).Scan(&hash, &title, &u.kept)
	if err == nil && hash == u.hash && title == u.title {
		u.unchanged = true
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return err
}

// extract is the text of a plain text or Markdown source. Anything else
// (a PDF, an image, any bytes that are not UTF-8 text) is refused: those
// readers stay in raglit.
func extract(_ context.Context, _ *space, u *unit) error {
	if bytes.IndexByte(u.data, 0) >= 0 || !utf8.Valid(u.data) {
		return errors.New("not plain text or Markdown (other kinds are raglit's)")
	}
	u.text = strings.TrimPrefix(string(u.data), "\ufeff")
	return nil
}

// fragment cuts the text into raglit's overlapping windows, at its default
// window, stride and floor.
func fragment(_ context.Context, _ *space, u *unit) error {
	w, st, fl := raglit.ResolveFragParams(0, 0, 0, 0)
	for _, f := range raglit.OverlapFragments(u.text, w, st, fl) {
		if strings.TrimSpace(f.Text) != "" {
			u.frags = append(u.frags, f)
		}
	}
	return nil
}

// embed gives each fragment a vector when an Embedder is set.
func (b *Backend) embed(ctx context.Context, _ *space, u *unit) error {
	if b.opt.Embedder == nil || len(u.frags) == 0 {
		return nil
	}
	texts := make([]string, len(u.frags))
	for i, f := range u.frags {
		texts[i] = f.Text
	}
	vecs, err := b.opt.Embedder.EmbedDocs(ctx, texts)
	if err != nil {
		return err
	}
	if len(vecs) != len(texts) {
		return fmt.Errorf("the embedder answered %d vectors for %d fragments", len(vecs), len(texts))
	}
	u.vecs = vecs
	return nil
}

// commit swaps the document's new fragments in and finishes its job, in
// one transaction (raglit pipeline.go commitDoc). Under s.mu.
func (s *space) commit(u *unit) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var docID int64
	if err := tx.QueryRow(`INSERT INTO documents(path, title, content_hash, added_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET title=excluded.title, content_hash=excluded.content_hash, added_at=excluded.added_at
		RETURNING id`, u.job.path, u.title, u.hash, time.Now().UnixNano()).Scan(&docID); err != nil {
		return err
	}
	if err := dropFragments(tx, docID); err != nil {
		return err
	}
	for i, f := range u.frags {
		var vec []byte
		if u.vecs != nil {
			vec = encodeVec(u.vecs[i])
		}
		var id int64
		if err := tx.QueryRow(`INSERT INTO fragments(doc_id, ord, text, start_off, end_off, vec) VALUES(?, ?, ?, ?, ?, ?) RETURNING id`,
			docID, i, f.Text, f.Start, f.End, vec).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO fragments_fts(rowid, text) VALUES(?, ?)`, id, f.Text); err != nil {
			return err
		}
	}
	if err := finish(tx, u.job.id, len(u.frags), nil); err != nil {
		return err
	}
	return tx.Commit()
}

// dropFragments deletes a document's fragments and their text mirror.
func dropFragments(tx *sql.Tx, docID int64) error {
	if _, err := tx.Exec(`DELETE FROM fragments_fts WHERE rowid IN (SELECT id FROM fragments WHERE doc_id = ?)`, docID); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM fragments WHERE doc_id = ?`, docID)
	return err
}

func (b *Backend) Forget(sp rag.Space, path string) (bool, error) {
	s, err := b.space(sp, false)
	if err != nil || s == nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var docID int64
	err = tx.QueryRow(`SELECT id FROM documents WHERE path = ?`, filepath.Clean(path)).Scan(&docID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := dropFragments(tx, docID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM documents WHERE id = ?`, docID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func encodeVec(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(x))
	}
	return out
}

func decodeVec(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}
