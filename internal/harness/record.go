package harness

// record.go — a session's full history: one append-only record beside the
// transcript (docs/decisions.md "dun owns a session's full history: one
// append-only record (Carl 2026-12-28)"; docs/graphs/session-history.yaml).
//
// The transcript is the model's context: a fold, a recap, a drop or an edit
// in place rewrites it. The record is what entered the store, in the order
// it entered: one line per entry, the transcript's bytes for it
// (encodeLocked), appended when the entry enters (enterLocked,
// enterAppendLocked: after the transcript's line) and never
// rewritten. An edit in place (rehead, clip, setText) does not touch it: it
// keeps what the person saw live. Mark lines say what is not an entry:
//
//	{"dunRecord":"segment","seq":N}         a segment's first line; N is the seq of the line after it
//	{"dunRecord":"drop","entry":ID}         dropEntry took the entry out of the store
//	{"dunRecord":"cleared","file":NAME}     /clear (Reset); NAME is the transcript it set aside, "" if none
//	{"dunRecord":"gap","entry":ID,"file":F} a fold this record did not see (seed, reconcile): the
//	                                        entries before marker ID are gone; F is the fold's text
//	                                        (<id>.folds/fold-<ID>.md, relative to the session dir), "" if none
//	{"dunRecord":"item","item":ID}          dund's work item ID is committed and became no entry (items.go)
//	{"dunRecord":"received","entry":ID,"text":T} a turn took the person's message ID, T their words, before
//	                                        its entry (received.go); a drop line with ID gives it back
//
// An entry line may end with "dunItems":[IDs]: the work items it is (items.go).
//
// Each line after a segment head has a seq, one more than the line before.
// Segments: the live one is <id>.record.jsonl; past recordSegBytes it is
// renamed <id>.record.N.jsonl (N from 1, the oldest lowest) and a new live
// one started. A rotation that would let the segments pass recordCapBytes
// removes the oldest whole segments first; the first head's seq then says
// where history starts (readRecord's Start).
//
// Only the engine writes it (Harness New calls openRecord); a reader of the
// transcript (SessionHistory, EndedMidTurn, …) opens no record. A crash
// mid-append leaves at most a torn last line: readRecord drops it, and
// openRecord cuts it off before the next append. No fsync, as the
// transcript.
//
// The file is a dotted name, so an engine that predates it ignores it: a
// session's id has no dot (scanIDsIn), and a child's sidecar is
// <id>.subN.jsonl, N a number (subNumFromPath). /close removes it with the
// other sidecars (removeSidecars); a prune keeps it (pruneTranscript).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// recordSegBytes is a segment's size before the record starts a new one;
// recordCapBytes is the most a session's record takes on disk.
const (
	recordSegBytes = 16 << 20
	recordCapBytes = 64 << 20
)

// The record's mark lines (see the file comment).
const (
	markSegment  = "segment"
	markDrop     = "drop"
	markCleared  = "cleared"
	markGap      = "gap"
	markItem     = "item"
	markReceived = "received"
)

// recordMark is a line of the record that is not an entry. Its keys are
// none of agent.Entry's, which JSON matches case-blind.
type recordMark struct {
	Mark  string `json:"dunRecord"`
	Seq   uint64 `json:"seq,omitempty"`
	Entry string `json:"entry,omitempty"`
	File  string `json:"file,omitempty"`
	Item  string `json:"item,omitempty"`
	Text  string `json:"text,omitempty"`
}

// sessionRecord is the engine's writer of one session's record.
type sessionRecord struct {
	session string // the transcript's path: the record's names derive from it
	size    int64  // the live segment's length as this writer left it
	next    uint64 // the seq of the next line
	newest  int    // the highest N of <id>.record.N.jsonl; 0: none
	failed  bool   // a write failed: said once
	// seg and limit are recordSegBytes and recordCapBytes; a test makes
	// them small.
	seg, limit int64
}

// recordPath is the live segment of the transcript at path.
func recordPath(path string) string {
	return strings.TrimSuffix(path, ".jsonl") + ".record.jsonl"
}

// recordSegmentPath is older segment n.
func recordSegmentPath(path string, n int) string {
	return fmt.Sprintf("%s.record.%d.jsonl", strings.TrimSuffix(path, ".jsonl"), n)
}

// recordSegments are the older segments' numbers, oldest first.
func recordSegments(path string) []int {
	stem := strings.TrimSuffix(path, ".jsonl") + ".record."
	matches, _ := filepath.Glob(stem + "*.jsonl")
	var out []int
	for _, m := range matches {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, stem), ".jsonl"))
		if err == nil && n > 0 {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// recordFiles are the record's segments in seq order, the live one last
// (when it exists).
func recordFiles(path string) []string {
	var out []string
	for _, n := range recordSegments(path) {
		out = append(out, recordSegmentPath(path, n))
	}
	if _, err := os.Stat(recordPath(path)); err == nil {
		out = append(out, recordPath(path))
	}
	return out
}

// recordLine is one line of the record read back: an entry as the file
// holds it (blob and media refs unresolved) or a mark.
type recordLine struct {
	Seq   uint64
	Entry *agent.Entry
	Mark  *recordMark
}

// recordRead is a whole record read back. Start is the seq history starts
// at; Dropped says older segments were removed by the cap.
type recordRead struct {
	Lines   []recordLine
	Start   uint64
	Dropped bool
}

// readRecord reads the record of the transcript at path. A torn last line
// (no newline, or not JSON) is left out. No record: an empty read.
func readRecord(path string) recordRead {
	var rr recordRead
	scanRecord(path, func(seq uint64, line []byte, m *recordMark) {
		if m != nil {
			if m.Mark == markSegment {
				if rr.Start == 0 {
					rr.Start = m.Seq
				}
				return
			}
			rr.Lines = append(rr.Lines, recordLine{Seq: seq, Mark: m})
			return
		}
		var e agent.Entry
		if json.Unmarshal(line, &e) == nil {
			rr.Lines = append(rr.Lines, recordLine{Seq: seq, Entry: &e})
		}
	})
	rr.Dropped = rr.Start > 1
	return rr
}

// scanRecord calls fn for each whole line of the record, in seq order: a
// segment head with m (seq 0), any other line with its seq and, for a mark,
// m. A line with no newline after it is torn and not read.
func scanRecord(path string, fn func(seq uint64, line []byte, m *recordMark)) (next uint64) {
	next = 1
	for _, f := range recordFiles(path) {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for len(data) > 0 {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				break // torn
			}
			line := data[:i]
			data = data[i+1:]
			if m, ok := markOf(line); ok {
				if m.Mark == markSegment {
					next = m.Seq
					fn(0, line, &m)
					continue
				}
				fn(next, line, &m)
			} else {
				fn(next, line, nil)
			}
			next++
		}
	}
	return next
}

// markOf is line's mark, if it is one.
func markOf(line []byte) (recordMark, bool) {
	if !bytes.HasPrefix(line, []byte(`{"dunRecord":`)) {
		return recordMark{}, false
	}
	var m recordMark
	if json.Unmarshal(line, &m) != nil || m.Mark == "" {
		return recordMark{}, false
	}
	return m, true
}

// write appends one line (no newline: write adds it) to the live segment,
// starting a segment when there is none or the live one is full. It
// returns the line's seq, 0 when the write failed.
func (r *sessionRecord) write(line []byte) uint64 {
	live := recordPath(r.session)
	if r.size > 0 && r.size+int64(len(line))+1 > r.seg {
		r.rotate()
	}
	var b []byte
	if r.size == 0 {
		head, _ := json.Marshal(recordMark{Mark: markSegment, Seq: r.next})
		b = append(head, '\n')
	}
	b = append(append(b, line...), '\n')
	f, err := os.OpenFile(live, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err == nil {
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		_ = os.Truncate(live, r.size) // no torn line before the next one
		if !r.failed {
			log.Printf("dun: session record %s: %v", live, err)
			r.failed = true
		}
		return 0
	}
	r.size += int64(len(b))
	r.next++
	return r.next - 1
}

// rotate renames the live segment to the next older one, then removes the
// oldest whole segments while the older ones and a full live one would pass
// the cap (limit).
func (r *sessionRecord) rotate() {
	if os.Rename(recordPath(r.session), recordSegmentPath(r.session, r.newest+1)) != nil {
		return // the live segment grows on: a write is not lost for it
	}
	r.newest++
	r.size = 0
	segs := recordSegments(r.session)
	sizes := make([]int64, len(segs))
	var total int64
	for i, n := range segs {
		if st, err := os.Stat(recordSegmentPath(r.session, n)); err == nil {
			sizes[i] = st.Size()
			total += sizes[i]
		}
	}
	for i := 0; i < len(segs)-1 && total+r.seg > r.limit; i++ {
		if os.Remove(recordSegmentPath(r.session, segs[i])) == nil {
			total -= sizes[i]
		}
	}
}

// enterLocked is the one way an entry enters the record: its line
// (encodeLocked) is appended to the record. It returns the entry's record
// seq, 0 for a store with no record or a failed write. recap, Compact (its
// marker) and reRoot (its marker) call it; Append, publish and
// appendSilent call enterAppendLocked. Caller holds mu.
func (s *sessionStore) enterLocked(e agent.Entry, items ...string) uint64 {
	return s.recordLocked(s.lineLocked(e), items)
}

// enterAppendLocked is enterLocked for an entry appended to the end
// (Append, publish, appendSilent): the transcript's line first, then the
// record's with its work items, so a crash between the two writes runs an
// item again rather than losing it (items.go). It returns the entry's
// record seq, as enterLocked. Caller holds mu.
func (s *sessionStore) enterAppendLocked(e agent.Entry, items ...string) uint64 {
	line := s.lineLocked(e)
	s.appendLocked(line)
	if betweenWrites != nil {
		betweenWrites()
	}
	return s.recordLocked(line, items)
}

// betweenWrites, set by a test, runs between an entry's transcript line
// and its record line: where a crash is the worst.
var betweenWrites func()

// lineLocked is e's line as the files hold it; nil for a store with no
// file. Caller holds mu.
func (s *sessionStore) lineLocked(e agent.Entry) []byte {
	if s.path == "" {
		return nil
	}
	var b bytes.Buffer
	s.encodeLocked(json.NewEncoder(&b), e)
	return b.Bytes()
}

// recordLocked appends line to the record with items, and notes them in
// the ledger. It returns the line's seq, 0 when none was written. Caller
// holds mu.
func (s *sessionStore) recordLocked(line []byte, items []string) uint64 {
	var seq uint64
	if line != nil && s.rec != nil {
		seq = s.rec.write(withItems(bytes.TrimSuffix(line, []byte("\n")), items))
	}
	s.noteItemsLocked(items)
	return seq
}

// markLocked appends a mark to the record and returns its seq, 0 when
// none was written. Caller holds mu.
func (s *sessionStore) markLocked(m recordMark) uint64 {
	if s.rec == nil {
		return 0
	}
	b, _ := json.Marshal(m)
	return s.rec.write(b)
}

// recordHave is what a record already holds, for catchUp.
type recordHave struct {
	keys    map[string]bool // entries, by recordKey; a dropped one too
	cleared map[string]bool // the cleared transcripts its cleared lines name
	gaps    map[string]bool // the fold markers its gap lines name
	// since is the time of its oldest entry when the cap removed older
	// segments, else 0: an entry older than that is one the cap took, not
	// one it lacks.
	since int64
}

// recordKey is how the record knows an entry it holds: its id, else its
// kind and time.
func recordKey(id, kind string, at int64) string {
	if id != "" {
		return id
	}
	return kind + "@" + strconv.FormatInt(at, 10)
}

// lightEntry is the part of a line catchUp reads.
type lightEntry struct {
	ID        string
	Kind      agent.EntryKind
	Content   string
	CreatedAt int64
}

func (e lightEntry) key() string { return recordKey(e.ID, string(e.Kind), e.CreatedAt) }

// openRecord starts the engine's record of this store's session: reads
// what the record holds (cutting off a torn last line), then appends what
// it lacks (catchUp). Called once, by the engine, after the store opens.
func (s *sessionStore) openRecord() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" || s.rec != nil {
		return
	}
	r := &sessionRecord{session: s.path, seg: recordSegBytes, limit: recordCapBytes}
	live := recordPath(s.path)
	if data, err := os.ReadFile(live); err == nil {
		whole := int64(bytes.LastIndexByte(data, '\n') + 1)
		if whole < int64(len(data)) {
			_ = os.Truncate(live, whole) // a torn last line
		}
		r.size = whole
	}
	if segs := recordSegments(s.path); len(segs) > 0 {
		r.newest = segs[len(segs)-1]
	}
	have := recordHave{keys: map[string]bool{}, cleared: map[string]bool{}, gaps: map[string]bool{}}
	start, first := uint64(0), true
	r.next = scanRecord(s.path, func(_ uint64, line []byte, m *recordMark) {
		if m != nil {
			switch m.Mark {
			case markSegment:
				if start == 0 {
					start = m.Seq
				}
			case markDrop:
				have.keys[m.Entry] = true
			case markCleared:
				have.cleared[m.File] = true
			case markGap:
				have.gaps[m.Entry] = true
			case markItem:
				s.noteItemsLocked([]string{m.Item})
			}
			return
		}
		s.noteItemsLocked(itemsOf(line))
		var e struct { // no Content: only the key is read
			ID        string
			Kind      agent.EntryKind
			CreatedAt int64
		}
		if json.Unmarshal(line, &e) == nil {
			have.keys[recordKey(e.ID, string(e.Kind), e.CreatedAt)] = true
			if first && start > 1 {
				have.since = e.CreatedAt
			}
			first = false
		}
	})
	s.rec = r
	s.itemsOut = nil // what the ledger had: not news
	s.catchUp(have)
}

// transcriptLine is one line of a transcript file: its bytes and the part
// catchUp reads.
type transcriptLine struct {
	raw []byte
	e   lightEntry
}

// readLines reads a transcript-shaped file's whole lines.
func readLines(path string) []transcriptLine {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []transcriptLine
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			break // the end; a line with no newline is torn
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		var e lightEntry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		out = append(out, transcriptLine{raw: line, e: e})
	}
	return out
}

// readSidecarEntries reads a sidecar's entries whole (writeSidecar writes
// them with content and media inline).
func readSidecarEntries(path string) []agent.Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []agent.Entry
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var e agent.Entry
		if dec.Decode(&e) != nil {
			return out
		}
		out = append(out, e)
	}
}

// citedSidecar is the sidecar a recap citation names (applyRecapText's
// "recap: … → <file>"), "" if none.
func citedSidecar(content string) string {
	i := strings.LastIndex(content, "→ ")
	if i < 0 {
		return ""
	}
	name := strings.TrimSpace(content[i+len("→ "):])
	if name == "" || strings.ContainsAny(name, `/\`) {
		return ""
	}
	return name
}

// catchUp appends to the record what it lacks, from the session's files:
// the cleared transcripts oldest first (each with its cleared line, unless
// the record has that line), then the transcript. The first open of a
// session with no record seeds it this way; every later open appends what
// an older engine wrote to the transcript alone (a rollback). Per entry:
//
//   - one the record holds (by id; a dropped one too) is skipped;
//   - a recap citation's sidecar entries go just before its replacement;
//   - a stub rehead left is written as its original, by id;
//   - a fold marker the record does not hold gets a gap line before it,
//     naming the fold's text when the file is there;
//   - a rehead original or recap entry no file places by id goes before
//     the first fold marker newer than it (that fold took it), else at the
//     end, oldest first.
//
// Not recoverable, and written as the transcript holds them: a clipped
// entry (its whole text is in the isolation tmp), a setText's images, and
// what a fold took (text only, in the fold file).
func (s *sessionStore) catchUp(have recordHave) {
	dir := filepath.Dir(s.path)
	stem := strings.TrimSuffix(filepath.Base(s.path), ".jsonl")
	cleared, _ := filepath.Glob(filepath.Join(dir, stem+".cleared.*.jsonl"))
	sort.Strings(cleared) // their names end in the time: oldest first

	type source struct {
		name    string // a cleared file's base; "" for the transcript
		lines   []transcriptLine
		cleared bool
	}
	var srcs []source
	missing := false
	// What the cap took is not missing: lines older than since go.
	kept := func(ls []transcriptLine) []transcriptLine {
		if have.since == 0 {
			return ls
		}
		out := ls[:0]
		for _, l := range ls {
			if l.e.CreatedAt >= have.since {
				out = append(out, l)
			}
		}
		return out
	}
	for _, c := range cleared {
		if have.cleared[filepath.Base(c)] {
			continue
		}
		ls := kept(readLines(c))
		if len(ls) == 0 && have.since != 0 {
			continue // all of it, and its cleared line, went with the cap
		}
		srcs = append(srcs, source{name: filepath.Base(c), lines: ls, cleared: true})
		missing = true
	}
	srcs = append(srcs, source{lines: kept(readLines(s.path))})
	if !missing {
		for _, l := range srcs[len(srcs)-1].lines {
			if !have.keys[l.e.key()] {
				missing = true
				break
			}
		}
	}
	if !missing {
		return
	}

	// The sidecars: recap spans by file, rehead originals by id.
	recaps := map[string][]agent.Entry{}
	if ms, _ := filepath.Glob(filepath.Join(dir, stem+".recap*.jsonl")); len(ms) > 0 {
		for _, m := range ms {
			recaps[filepath.Base(m)] = readSidecarEntries(m)
		}
	}
	originals := map[string]agent.Entry{}
	reheads, _ := filepath.Glob(filepath.Join(dir, stem+".rehead*.jsonl"))
	sort.Strings(reheads)
	for _, m := range reheads {
		for _, e := range readSidecarEntries(m) {
			if e.ID != "" {
				originals[e.ID] = e
			}
		}
	}
	// What a file places by id: the rest of the sidecars' entries are
	// placed by time (unplaced).
	placed := map[string]bool{}
	cited := map[string]bool{}
	for _, src := range srcs {
		for _, l := range src.lines {
			placed[l.e.key()] = true
			if l.e.Kind == kindRecap {
				cited[citedSidecar(l.e.Content)] = true
			}
		}
	}
	for name, es := range recaps {
		if cited[name] {
			for _, e := range es {
				placed[recordKey(e.ID, string(e.Kind), e.CreatedAt)] = true
			}
		}
	}
	var unplaced []agent.Entry
	for name, es := range recaps {
		if !cited[name] {
			unplaced = append(unplaced, es...)
		}
	}
	for _, e := range originals {
		unplaced = append(unplaced, e)
	}
	sort.SliceStable(unplaced, func(i, j int) bool { return unplaced[i].CreatedAt < unplaced[j].CreatedAt })

	done := have.keys
	emitEntry := func(e agent.Entry) {
		k := recordKey(e.ID, string(e.Kind), e.CreatedAt)
		if done[k] {
			return
		}
		done[k] = true
		if o, ok := originals[e.ID]; ok && e.ID != "" {
			e = o
		}
		var b bytes.Buffer
		s.encodeLocked(json.NewEncoder(&b), e)
		s.rec.write(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	}
	emitLine := func(l transcriptLine) {
		k := l.e.key()
		if done[k] {
			return
		}
		if _, ok := originals[l.e.ID]; ok && l.e.ID != "" {
			var e agent.Entry
			if json.Unmarshal(l.raw, &e) == nil {
				emitEntry(e)
			}
			return
		}
		done[k] = true
		s.rec.write(l.raw)
	}
	emitUnplaced := func(before int64) {
		rest := unplaced[:0]
		for _, e := range unplaced {
			if before < 0 || e.CreatedAt < before {
				if e.CreatedAt >= have.since && !placed[recordKey(e.ID, string(e.Kind), e.CreatedAt)] {
					emitEntry(e)
				}
				continue
			}
			rest = append(rest, e)
		}
		unplaced = rest
	}

	for _, src := range srcs {
		// A citation's sidecar goes before its replacement: the line before
		// the citation when that is an assistant entry, else the citation.
		before := map[int]string{}
		for i, l := range src.lines {
			if l.e.Kind != kindRecap {
				continue
			}
			name := citedSidecar(l.e.Content)
			if _, ok := recaps[name]; !ok {
				continue
			}
			at := i
			if i > 0 && src.lines[i-1].e.Kind == agent.KindAssistant {
				at = i - 1
			}
			before[at] = name
		}
		for i, l := range src.lines {
			if name, ok := before[i]; ok {
				for _, e := range recaps[name] {
					if e.CreatedAt >= have.since {
						emitEntry(e)
					}
				}
			}
			if l.e.Kind == agent.KindCompaction && !done[l.e.key()] && !have.gaps[l.e.ID] {
				emitUnplaced(l.e.CreatedAt)
				gap := recordMark{Mark: markGap, Entry: l.e.ID}
				if l.e.ID != "" {
					f := filepath.Join(stem+".folds", foldFileName("fold-"+l.e.ID))
					if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
						gap.File = f
					}
				}
				b, _ := json.Marshal(gap)
				s.rec.write(b)
				have.gaps[l.e.ID] = true
			}
			emitLine(l)
		}
		if src.cleared {
			b, _ := json.Marshal(recordMark{Mark: markCleared, File: src.name})
			s.rec.write(b)
		}
	}
	emitUnplaced(-1)
}
