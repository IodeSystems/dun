package port

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/iodesystems/dun/internal/rag"
)

// The durable ingest queue (raglit queue.go). Enqueue returns at once; a
// job moves pending → running → done | error as Process works it, and the
// table is in the space's own file, so it survives a restart.

// enqueueInsertSQL inserts a pending job unless one for the path is already
// pending or running, in ONE statement: the NOT EXISTS and the insert see
// the same queue, so two callers racing on a path cannot both insert
// (raglit queue.go, enqueueInsertSQL). Never deduped against done: a
// changed document must be readable again.
const enqueueInsertSQL = `INSERT INTO ingest_jobs(path, title, state, enqueued_at)
	SELECT ?, ?, 'pending', ?
	 WHERE NOT EXISTS (SELECT 1 FROM ingest_jobs WHERE path = ? AND state IN ('pending','running'))
	RETURNING id`

const enqueueExistingSQL = `SELECT id FROM ingest_jobs WHERE path = ? AND state IN ('pending','running') ORDER BY id LIMIT 1`

// Enqueue queues every doc in one transaction (raglit EnqueueMany: one
// commit, not one per file), each returning a new job or the pending one
// that already covers its path.
func (b *Backend) Enqueue(sp rag.Space, docs ...rag.Doc) ([]int64, error) {
	for _, d := range docs {
		if err := rag.CheckDoc(d); err != nil {
			return nil, err
		}
	}
	s, err := b.space(sp, true)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids := make([]int64, len(docs))
	for i, d := range docs {
		if ids[i], err = enqueueOne(tx, filepath.Clean(d.Path), d.Title); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

// enqueueOne is the insert, or the job that already covers path.
func enqueueOne(tx *sql.Tx, path, title string) (int64, error) {
	var id int64
	err := tx.QueryRow(enqueueInsertSQL, path, title, time.Now().UnixNano(), path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(enqueueExistingSQL, path).Scan(&id)
	}
	if err != nil {
		return 0, fmt.Errorf("rag: enqueue %s: %w", path, err)
	}
	return id, nil
}

// job is a claimed job.
type job struct {
	id          int64
	path, title string
}

// claim moves the oldest pending job to running and returns it; nil when
// none is pending. One UPDATE ... RETURNING, as raglit's claim, so no read
// snapshot is upgraded to a write.
func (s *space) claim() (*job, error) {
	var j job
	err := s.db.QueryRow(`UPDATE ingest_jobs SET state='running', started_at=?
		 WHERE id = (SELECT id FROM ingest_jobs WHERE state='pending' ORDER BY id LIMIT 1)
		RETURNING id, path, title`, time.Now().UnixNano()).Scan(&j.id, &j.path, &j.title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// finish ends a job: done with its fragment count, or error with why
// (cut to 500, as raglit's FailJob).
func finish(q execer, id int64, fragments int, jobErr error) error {
	state, msg := rag.Done, ""
	if jobErr != nil {
		state, msg = rag.Error, jobErr.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, err := q.Exec(`UPDATE ingest_jobs SET state=?, error=?, fragments=?, finished_at=? WHERE id=?`,
		string(state), msg, fragments, time.Now().UnixNano(), id)
	return err
}

// requeue puts a job cut off by a stop back to pending (raglit RequeueJob).
func (s *space) requeue(id int64) error {
	_, err := s.db.Exec(`UPDATE ingest_jobs SET state='pending', started_at=0 WHERE id=?`, id)
	return err
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func (b *Backend) Jobs(sp rag.Space, limit int) ([]rag.Job, error) {
	s, err := b.space(sp, false)
	if err != nil || s == nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT id, path, title, state, error, fragments FROM ingest_jobs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rag.Job
	for rows.Next() {
		var j rag.Job
		var state string
		if err := rows.Scan(&j.ID, &j.Path, &j.Title, &state, &j.Error, &j.Fragments); err != nil {
			return nil, err
		}
		j.State = rag.State(state)
		out = append(out, j)
	}
	return out, rows.Err()
}
