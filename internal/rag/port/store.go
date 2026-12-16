package port

import (
	"database/sql"
	"os"
	"path/filepath"
)

// schema is raglit's sql/schema.sql cut to what the plain-text path needs:
// documents, their fragments (with an optional vector), an FTS5 mirror of
// the fragments' text, and the ingest queue.
const schema = `
CREATE TABLE IF NOT EXISTS documents (
  id           INTEGER PRIMARY KEY,
  path         TEXT NOT NULL UNIQUE,
  title        TEXT NOT NULL DEFAULT '',
  content_hash TEXT NOT NULL DEFAULT '',
  added_at     INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS fragments (
  id        INTEGER PRIMARY KEY,
  doc_id    INTEGER NOT NULL REFERENCES documents(id),
  ord       INTEGER NOT NULL,
  text      TEXT NOT NULL,
  start_off INTEGER NOT NULL,
  end_off   INTEGER NOT NULL,
  vec       BLOB
);
CREATE INDEX IF NOT EXISTS fragments_doc ON fragments(doc_id);
-- The text mirror: rowid is the fragment's id. Written and deleted with the
-- fragments in commit and forget, in the same transaction.
CREATE VIRTUAL TABLE IF NOT EXISTS fragments_fts USING fts5(text);
CREATE TABLE IF NOT EXISTS ingest_jobs (
  id          INTEGER PRIMARY KEY,
  path        TEXT NOT NULL,
  title       TEXT NOT NULL DEFAULT '',
  state       TEXT NOT NULL,
  error       TEXT NOT NULL DEFAULT '',
  fragments   INTEGER NOT NULL DEFAULT 0,
  enqueued_at INTEGER NOT NULL,
  started_at  INTEGER NOT NULL DEFAULT 0,
  finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS ingest_jobs_path_state ON ingest_jobs(path, state);
CREATE INDEX IF NOT EXISTS ingest_jobs_state ON ingest_jobs(state, id);
`

// openDB opens (making) the index at p. One connection: every statement on
// a space is serialized, which is all a host's one owner needs, and leaves
// no SQLITE_BUSY to handle. A job left running by a process that stopped
// mid-job goes back to pending: this process is the space's only worker.
func openDB(p string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+p+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`UPDATE ingest_jobs SET state='pending', started_at=0 WHERE state='running'`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
