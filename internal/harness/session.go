package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/internal/sandbox"
)

// Session persistence layout — à la ~/.claude, scoped by the workspace ROOT.
//
//	~/.dun/sessions/<encoded-root>/<id>.jsonl
//
// The scope is the ORIGINAL workspace directory (the repo you ran dun on), NOT
// the ephemeral per-run worktree — so `dun --continue` in a repo resumes that
// repo's last conversation. $DUN_HOME overrides ~/.dun.

// SessionsDir is the root of dun's session storage (~/.dun/sessions).
func SessionsDir() string { return filepath.Join(dunhome.Dir(), "sessions") }

// RootDir is the sessions directory for one workspace root.
//
// When the directory is registered in the project registry, sessions live
// under $DUN_HOME/sessions/<project-id>/ — keyed by the registry id, not the
// path, so a linked worktree shares its source repo's sessions and a moved
// repo keeps them. The old path-keyed location (~/.dun/sessions/<encoded-root>/)
// is migrated by copy on first use: the old files are copied into the new
// directory (never deleted), so a session is resumable from the new location.
//
// A directory dun has never seen (unregistered) falls back to the path-keyed
// layout, which is what an older dun wrote and what dund's disk-scan reads.
func RootDir(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	// Registered project: key by id.
	if p := project.Resolve(abs); p != nil {
		dir := project.SessionDir(p.ID)
		// Migrate the old path-keyed contents on first use.
		migrateLegacySessions(legacyRootDir(abs), dir)
		return dir
	}
	// Unregistered: the old path-keyed layout.
	name := strings.NewReplacer(string(os.PathSeparator), "-", " ", "_").Replace(abs)
	return filepath.Join(SessionsDir(), name)
}

// legacyRootDir is the old path-keyed sessions directory for root.
func legacyRootDir(root string) string {
	name := strings.NewReplacer(string(os.PathSeparator), "-", " ", "_").Replace(root)
	return filepath.Join(SessionsDir(), name)
}

// migrateLegacySessions copies every entry from legacyDir into newDir,
// skipping files that are already present (idempotent). The source is never
// deleted: the old location is the user's data, and a half-finished copy
// can be retried. A missing legacyDir is the normal case for a project
// registered for the first time.
func migrateLegacySessions(legacyDir, newDir string) {
	if legacyDir == newDir {
		return
	}
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		return // no legacy directory: nothing to migrate
	}
	for _, e := range entries {
		from := filepath.Join(legacyDir, e.Name())
		to := filepath.Join(newDir, e.Name())
		if e.IsDir() {
			migrateDirTree(from, to)
		} else {
			migrateOneFile(from, to)
		}
	}
}

// migrateOneFile copies a single file if it is not already in the destination.
func migrateOneFile(from, to string) {
	if _, err := os.Stat(to); err == nil {
		return // already migrated
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return
	}
	_ = fsutil.WriteAtomic(to, data, 0o600)
}

// migrateDirTree recursively copies the tree under src into dst, skipping
// files that are already present.
func migrateDirTree(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dst, e.Name())
		if e.IsDir() {
			migrateDirTree(from, to)
		} else {
			migrateOneFile(from, to)
		}
	}
}

// NewSessionFile returns the path for a fresh session under root, plus its id.
//
// The id is a timestamp to the second, and two dun processes started in one
// workspace within a second used to get the SAME file: the second loaded the
// first's history and rewrote the file under it (found in M0, 2026-10-20, when
// back-to-back probe sessions 0.6s apart shared one transcript). So the file
// is claimed with O_EXCL, and a taken id gets a "-2", "-3"… suffix, which still
// sorts after the bare id and before the next second's.
func NewSessionFile(root string) (path, id string) {
	base := time.Now().Format("20060102-150405")
	dir := RootDir(root)
	_ = os.MkdirAll(dir, 0o700)
	for n := 1; n <= 99; n++ {
		id = base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		path = filepath.Join(dir, id+".jsonl")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return path, id
		}
		if !os.IsExist(err) {
			break // not a collision (permissions, disk): let the store report it
		}
	}
	return filepath.Join(dir, base+".jsonl"), base
}

// sessionIDs lists the session ids under root, unsorted. A session id never
// contains a dot: "<id>.recapN.jsonl", "<id>.reheadN.jsonl" and
// "<id>.subN.jsonl" are a session's sidecars and children, not sessions — a
// lexical "latest" over all *.jsonl picked "<id>.rehead1" over "<id>" itself.
//
// An EMPTY session file is skipped too: NewSessionFile claims the file at
// start, so a dun that exits before saying anything leaves one, and
// --continue must not resume a conversation that never happened. Those are
// removed by PruneSessions (emptySessionIDs).
func sessionIDs(root string) []string {
	ids, _ := scanSessionIDs(root)
	return ids
}

// emptySessionIDs lists claimed-but-empty sessions last modified before
// cutoff — old enough that no live process is about to write to them.
func emptySessionIDs(root string, cutoff time.Time) []string {
	_, empty := scanSessionIDs(root)
	var out []string
	for id, mod := range empty {
		if mod.Before(cutoff) {
			out = append(out, id)
		}
	}
	return out
}

func scanSessionIDs(root string) (ids []string, empty map[string]time.Time) {
	return scanIDsIn(RootDir(root))
}

// SessionIDsIn is sessionIDs for a session directory already resolved
// (RootDir, or project.SessionDir), so the caller pays for no lookup.
func SessionIDsIn(dir string) []string {
	ids, _ := scanIDsIn(dir)
	return ids
}

func scanIDsIn(dir string) (ids []string, empty map[string]time.Time) {
	entries, _ := os.ReadDir(dir)
	empty = map[string]time.Time{}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(n, ".jsonl")
		if strings.Contains(id, ".") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() == 0 {
			empty[id] = info.ModTime()
			continue
		}
		ids = append(ids, id)
	}
	return ids, empty
}

// SessionAsked reports whether anything was asked in a session: a user
// message in its transcript or in an archive of it — the transcript /clear set
// aside ("<id>.cleared.<time>.jsonl") or a recap's ("<id>.recapN.jsonl").
// It is THE rule for "this session was used": PruneSessions and dund both ask
// it, so what one keeps the other keeps too. /clear leaves a transcript of
// notices only, and judging by that alone deleted the archive with the
// session (2026-11-14).
//
// A file that cannot be read counts as asked: it is exactly the one to look
// at. A transcript that does not exist does not. It never creates anything.
func SessionAsked(root, id string) bool { return SessionAskedIn(RootDir(root), id) }

// SessionAskedIn is SessionAsked for a session directory already resolved.
func SessionAskedIn(dir, id string) bool {
	files := []string{filepath.Join(dir, sessionFileName(id))}
	for _, pat := range []string{".cleared.*.jsonl", ".recap*.jsonl"} {
		m, _ := filepath.Glob(filepath.Join(dir, id+pat))
		files = append(files, m...)
	}
	for _, f := range files {
		if fileAsked(f) {
			return true
		}
	}
	return false
}

// fileAsked reports whether a transcript file holds a user message (typed, or
// delivered mid-turn), or cannot be read. One user message after any number
// of notices still counts, so a file with none is read to its end — once:
// dund's session list asks this of every saved session of every workspace on
// each call, and it re-read whole transcripts every time (2026-12-11).
// askedCache keeps, per file, the answer and how far it was read: a yes is
// kept (a transcript is appended to, never unasked), a no is read on from
// where it stopped once the file grows, and a file that shrank (rewritten)
// is read again from its start.
func fileAsked(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return !os.IsNotExist(err)
	}
	askedMu.Lock()
	c, ok := askedCache[path]
	askedMu.Unlock()
	if ok && c.asked && st.Size() >= c.size {
		return true
	}
	from := int64(0)
	if ok && st.Size() >= c.size {
		if st.Size() == c.size && st.ModTime().Equal(c.mtime) {
			return false
		}
		from = c.size // read on from the end of the last read
	}
	asked, size, partial, err := scanAsked(path, from)
	if err != nil {
		return true // cannot be read: kept, as before
	}
	if partial {
		return asked // its last line is still being written: not kept
	}
	askedMu.Lock()
	if len(askedCache) > askedCacheMax {
		clear(askedCache)
	}
	askedCache[path] = askedEntry{size: size, mtime: st.ModTime(), asked: asked}
	askedMu.Unlock()
	return asked
}

type askedEntry struct {
	size  int64 // read up to here (whole lines)
	mtime time.Time
	asked bool
}

var (
	askedMu    sync.Mutex
	askedCache = map[string]askedEntry{}
)

const askedCacheMax = 50_000

// scanAsked reads path from offset from (a line start) for a user message:
// whether one is there, the offset just past the last whole line read, and
// whether the answer came from a last line without its newline yet.
func scanAsked(path string, from int64) (asked bool, off int64, partial bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0, false, err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return false, 0, false, err
	}
	r := bufio.NewReaderSize(f, 64*1024)
	off = from
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			// A last line without its newline is still being written: not
			// counted as read, so the next call reads it whole.
			if err == io.EOF {
				if strings.TrimSpace(string(line)) != "" {
					return lineAsked(line), off, true, nil
				}
				return false, off, false, nil
			}
			return false, 0, false, err
		}
		off += int64(len(line))
		if lineAsked(line) {
			return true, off, false, nil
		}
	}
}

// lineAsked: a transcript line that is a user message, or not JSON (a
// file that cannot be read is kept).
func lineAsked(line []byte) bool {
	if len(strings.TrimSpace(string(line))) == 0 {
		return false
	}
	var e struct {
		Kind string `json:"Kind"`
	}
	if json.Unmarshal(line, &e) != nil {
		return true
	}
	return e.Kind == string(agent.KindUser) || e.Kind == string(kindDelivered)
}

// SessionFile is the path for a specific session id under root.
// A sub-agent's id (<parent>.<n>) is its transcript beside its parent's.
func SessionFile(root, id string) string {
	return filepath.Join(RootDir(root), sessionFileName(id))
}

// LatestSession returns the most recent session id for root, or "" if none.
func LatestSession(root string) string {
	ids := sessionIDs(root)
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids) // ids are timestamps → lexical sort = chronological
	return ids[len(ids)-1]
}

// ListSessions returns the session ids for root, newest first.
func ListSessions(root string) []string {
	ids := sessionIDs(root)
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

// ListAskedSessions returns the ids of sessions that were asked in
// (SessionAsked), newest first, at most limit of them (limit <= 0: all). It
// includes a session whose live transcript is empty or notices-only after a
// /clear: the archive holds the ask. Every listing goes through it.
func ListAskedSessions(root string, limit int) []string {
	ids, empty := scanSessionIDs(root)
	for id := range empty {
		ids = append(ids, id)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if limit > 0 && len(out) >= limit {
			break
		}
		if SessionAsked(root, id) {
			out = append(out, id)
		}
	}
	return out
}

// SessionInfo is one saved session, summarized for a picker.
//
// The id alone is a timestamp, which tells you when but never WHICH — and a
// workspace accumulates dozens. Preview is the opening ask, because that is
// how a person actually recognises a conversation ("the one where I asked about
// compaction"), and Entries separates a real session from the two-line one you
// abandoned.
type SessionInfo struct {
	ID      string
	Path    string
	ModTime time.Time
	Entries int
	Preview string
	// Last is the latest user message, when it is not the opening one: what
	// the session was about by the end (USER 2026-10-29). "" when the end of
	// the file holds none.
	Last string
}

// previewScanLimit bounds the work a picker does. Sessions are append-only
// JSONL and can reach megabytes; the opening ask is in the first few entries,
// so scanning past this only refines the entry COUNT, and an exact count is
// not worth making the picker wait.
const previewScanLimit = 4000

// ListSessionInfo summarizes every saved session with a user message in it for
// a workspace root, newest first. Unreadable sessions are listed with what is
// known rather than hidden — a session you cannot open is exactly the one you
// want to see.
func ListSessionInfo(root string) []SessionInfo {
	ids := ListAskedSessions(root, 0)
	out := make([]SessionInfo, 0, len(ids))
	for _, id := range ids {
		path := SessionFile(root, id)
		info := SessionInfo{ID: id, Path: path}
		if st, err := os.Stat(path); err == nil {
			info.ModTime = st.ModTime()
		}
		info.Entries, info.Preview, _ = scanSession(path)
		if last := readTail(path).Ask; last != info.Preview {
			info.Last = last
		}
		out = append(out, info)
	}
	return out
}

// scanSession counts entries and lifts the first user message; unreadable is
// a file that would not open or a line that is not an entry.
func scanSession(path string) (entries int, preview string, unreadable bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", true
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() && entries < previewScanLimit {
		entries++
		if preview != "" {
			continue
		}
		var e struct {
			Kind    string `json:"Kind"`
			Content string `json:"Content"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			unreadable = true
			continue
		}
		if e.Kind != string(agent.KindUser) {
			continue
		}
		preview = strings.Join(strings.Fields(e.Content), " ")
	}
	return entries, preview, unreadable || sc.Err() != nil
}

// lastTailBytes is how much of a session's end readTail reads: a
// session can be megabytes, and its last ask is near the end.
const lastTailBytes = 512 << 10

// SessionTail is what the end of a session file says about it, read from
// its last lastTailBytes, never the whole transcript; a field the tail
// does not hold is zero.
type SessionTail struct {
	Ask string // the latest user message, on one line
	// LLMAt is when the model last answered: the newest entry a round
	// produced (Usage is stamped on it).
	LLMAt time.Time
	// Edited is the path the newest write, edit, move (its target) or
	// delete named, as the model wrote it; edits through bash are not
	// seen, and a write of the plan file is not counted.
	Edited string
}

// ReadSessionTail is SessionTail of session id in session directory dir.
func ReadSessionTail(dir, id string) SessionTail {
	return readTail(filepath.Join(dir, sessionFileName(id)))
}

func readTail(path string) SessionTail {
	var t SessionTail
	f, err := os.Open(path)
	if err != nil {
		return t
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return t
	}
	off := max(0, st.Size()-lastTailBytes)
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return t
	}
	lines := strings.Split(string(buf), "\n")
	if off > 0 {
		lines = lines[1:] // starts mid-line
	}
	for i := len(lines) - 1; i >= 0 && (t.Ask == "" || t.LLMAt.IsZero() || t.Edited == ""); i-- {
		var e struct {
			Kind      string          `json:"Kind"`
			Content   string          `json:"Content"`
			ToolName  string          `json:"ToolName"`
			Usage     json.RawMessage `json:"Usage"`
			CreatedAt int64           `json:"CreatedAt"`
		}
		if json.Unmarshal([]byte(lines[i]), &e) != nil {
			continue
		}
		switch {
		case e.Kind == string(agent.KindUser):
			if t.Ask == "" {
				t.Ask = strings.Join(strings.Fields(e.Content), " ")
			}
		case e.Kind == string(agent.KindToolCall) && t.Edited == "":
			t.Edited = editedPath(e.ToolName, e.Content)
		}
		if t.LLMAt.IsZero() && len(e.Usage) > 0 && string(e.Usage) != "null" && e.CreatedAt > 0 {
			t.LLMAt = time.Unix(0, e.CreatedAt)
		}
	}
	return t
}

// editedPath is the file a file-changing call names: dun's write, the
// file tools' write, edit, move (to) and delete; "" for any other call
// and for the plan file.
func editedPath(tool, args string) string {
	key := "path"
	switch strings.TrimPrefix(tool, "file_") {
	case "write", "edit", "delete":
	case "move":
		key = "to"
	default:
		return ""
	}
	var a map[string]any
	if json.Unmarshal([]byte(args), &a) != nil {
		return ""
	}
	p, _ := a[key].(string)
	p = strings.TrimSpace(p)
	if p == "$DUN_PLAN" || strings.Contains(p, ".plan"+string(filepath.Separator)) || filepath.Base(p) == "plan.md" && strings.HasPrefix(filepath.Base(filepath.Dir(p)), "dun-") {
		return ""
	}
	return p
}

// LastAsk is the latest user message of session id in session directory dir,
// read from the end of its file, never the whole transcript. "" when the tail
// holds none.
func LastAsk(dir, id string) string { return ReadSessionTail(dir, id).Ask }

// SessionMeta stores the worktree info alongside a session so that resume
// can reuse the same worktree (preserving file edits).
type SessionMeta struct {
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	// Profile is the session's work-style profile (profiles.go), fixed
	// when it started: vanilla or task-driver; "default" (its name until
	// 2026-12-17) or "" (a meta from before 2026-12-09) is vanilla. The
	// lean and from_legacy keys an older dun wrote beside it are not read
	// (dropped 2026-12-17: no meta needed them).
	Profile string `json:"profile,omitempty"`
	// Outbox is whether the outbox was on when the session started
	// (outbox.go), fixed for it as its profile is; nil in a meta from
	// before 2026-12-17, which OutboxFor fills in.
	Outbox *bool `json:"outbox,omitempty"`
	// Box is the session's sandbox (sandbox.go): agentkit's
	// stamp, kept so a resumed engine runs at the same one. nil: none.
	Box *sandbox.Stamp `json:"box,omitempty"`
	// Conversation is the id of the conversation the session is in now
	// (FirstConversationID of the session id until the first /clear
	// bumps it). Empty in a meta from before conversations had ids:
	// SessionConversationID derives the first id for such a session,
	// so nothing migrates. The id lives here, not in the transcript
	// or the file name: a /clear bumps it beside the moved-aside
	// transcript, and the session's other sidecars keep their names.
	Conversation string `json:"conversation,omitempty"`
}

// MetaFile returns the path for the .meta.json sidecar of a session.
func MetaFile(root, id string) string {
	return filepath.Join(RootDir(root), id+".meta.json")
}

// StatsFile is the session's .stats.json sidecar: the totals the next engine
// on the session seeds from (cmd/dun/tally.go).
func StatsFile(root, id string) string {
	return filepath.Join(RootDir(root), id+".stats.json")
}

// SaveSessionMeta writes the worktree metadata for a session.
func SaveSessionMeta(root, id string, meta SessionMeta) error {
	return saveMetaFile(MetaFile(root, id), meta)
}

func saveMetaFile(path string, meta SessionMeta) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, data, 0o600)
}

// LoadSessionMeta reads the worktree metadata for a session, or zero if none.
func LoadSessionMeta(root, id string) SessionMeta { return loadMetaFile(MetaFile(root, id)) }

// FirstConversationID is the id of a session's first conversation: derived
// from the session id, so a session never cleared — and one whose meta
// predates conversation ids — resolves to it without anything written.
func FirstConversationID(id string) string {
	if id == "" {
		return "c1"
	}
	return id + ".c1"
}

// NextConversationID is the id after current: its .cN suffix stepped by
// one. An empty or unrecognised current is the first conversation, so
// the next is the second.
func NextConversationID(id, current string) string {
	if i := strings.LastIndex(current, ".c"); i > 0 {
		if n, err := strconv.Atoi(current[i+2:]); err == nil && n >= 1 {
			return current[:i+2] + strconv.Itoa(n+1)
		}
	}
	if id == "" {
		return "c2"
	}
	return id + ".c2"
}

// SessionConversationID is the conversation session id is in now: the
// one its meta carries, or the first id derived from the session id
// when the meta carries none (never cleared, or written before
// conversation ids existed).
func SessionConversationID(root, id string) string {
	if c := LoadSessionMeta(root, id).Conversation; c != "" {
		return c
	}
	return FirstConversationID(id)
}

// BumpSessionConversation records the next conversation for session id
// in its meta (preserving what else the meta records) and returns it.
// A /clear calls it after the transcript is moved aside, so the new
// conversation starts under a new id while the session keeps its own.
// A session without a file-backed id keeps the derived first id.
func BumpSessionConversation(root, id string) string {
	if id == "" {
		return FirstConversationID(id)
	}
	meta := LoadSessionMeta(root, id)
	next := NextConversationID(id, meta.Conversation)
	meta.Conversation = next
	if err := SaveSessionMeta(root, id, meta); err != nil {
		return next
	}
	return next
}

func loadMetaFile(path string) SessionMeta {
	data, err := os.ReadFile(path)
	if err != nil {
		return SessionMeta{}
	}
	var meta SessionMeta
	if json.Unmarshal(data, &meta) != nil {
		return SessionMeta{}
	}
	return meta
}

// DunHome is $DUN_HOME, else ~/.dun.
func DunHome() string { return filepath.Dir(SessionsDir()) }
