package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/fsutil"
)

// sessionStore is dun's conversation store: the agent.Store the Turn loop needs,
// plus the inbox helpers. It keeps entries in memory and — when Path is set —
// mirrors them to a JSONL session file (one Entry per line), so a session can be
// RESUMED later. Sessions live under ~/.dun/sessions/<root>/<id>.jsonl, scoped
// by the workspace ROOT (see session.go), à la ~/.claude. Path "" = in-memory
// only (no persistence).
//
// The transcript is the model's context, not the session's history: what
// entered the store goes to the record too (record.go, enterLocked), which
// nothing rewrites.
//
// A new entry at the end is APPENDED to the file (one line, O_APPEND); any
// other change (a fold, a recap, a drop, an edit of an entry in place, Reset)
// rewrites the file wholesale, atomically (temp file + rename). The rewrite
// on every append cost ~50 ms at 8000 entries, on the engine's input reader
// (i_1m8ahnbd9c7n63pm19fvmw); the append costs one line. onDisk says when
// the append is safe: the file holds exactly entries[:onDisk], diskSize bytes
// long, as this store last wrote it. Anything else (a just-loaded file, which
// may end in a torn line; a failed write; a file some other hand changed, so
// its size is not diskSize) takes the full rewrite, which is always correct.
// A crash mid-append leaves at most one torn last line: load drops it (the
// decoder stops there) and the first write after a load is a full rewrite,
// so nothing is ever appended after torn bytes. Neither path fsyncs, as
// fsutil.WriteAtomic does not: a crash of the process loses no entry
// written, a crash of the machine may lose the newest ones.
//
// Large entry contents (a node_read of a whole file, a big diff, verbose exec
// output) are EXTRACTED to content-addressed blobs (blobs/<sha>.blob) and the
// JSONL keeps only a ref — so the session stays lean and identical reads dedup
// by hash. Extraction is disk-only: in-memory entries always hold full content
// (the model sees everything), and load re-materializes refs back to content.
type sessionStore struct {
	mu        sync.Mutex
	entries   []agent.Entry
	unclaimed int
	// toolCalls counts the tool calls appended since open; never goes back
	// (a fold does not lower it). Whether a turn made any (autoturn.go, until.go).
	toolCalls uint64
	path      string // "" = memory only
	// onDisk is how many leading entries the file holds, exactly as this
	// store last wrote them, and diskSize its length then; -1 = unknown
	// (just loaded, or a write failed). Only appendLocked's cheap path reads
	// them. INVARIANT: whatever changes entries other than by appending one
	// at the end calls flushLocked, which rewrites the file and resets both.
	onDisk   int
	diskSize int64
	onNotify func(string)
	// onMetaNote sees a model-only note (modelsNote) appended — its tag and
	// its content — so a live UI can draw the chip the replay's history
	// items draw. Called outside mu, like onNotify.
	onMetaNote func(tag, text string)
	// onEntry sees every entry appended, with its number (seq): a sub-agent's
	// store forwards them to a person watching it (subagent.go, watch).
	// Called outside mu.
	onEntry func(e agent.Entry, seq uint64)
	// onRecord sees each entry agentkit appends (Append only: not a silent
	// note, not a published message), outside mu: what files the repairs
	// and the tool errors in the rounds ledger (repairs.go). Separate from
	// onEntry, which a sub-agent's watch replaces.
	onRecord func(agent.Entry)
	// suspended are the calls whose question the engine's stop cut: they
	// get no result in this process (replay.go).
	suspended map[string]bool
	seq       uint64 // entries appended since open; never goes back
	// onToolResult sees each tool result once it is stored, outside mu:
	// what records the messages it carried after it (delivery.go).
	onToolResult func(agent.Entry)
	// onCommit sees each entry appended to the record with its record seq
	// (record.go), in the record's order, outside mu: the engine's commit
	// event (docs/dun-acp.md "The incremental load"). commits are the ones
	// not yet delivered; commitMu makes one caller deliver them at a time,
	// so a later entry's commit never goes before an earlier one's.
	onCommit func(e agent.Entry, recordSeq uint64)
	commits  []committed
	commitMu sync.Mutex
	// rec writes the session's record (record.go); nil in a store no
	// engine opened it for (openRecord): a reader of the transcript.
	rec *sessionRecord
	// The work items' ledger (items.go): ids committed, the newest, the
	// ones not yet told to onItems, and the ones a tool result will carry
	// (by call id).
	ledger    map[string]bool
	lastItem  string
	itemsOut  []string
	onItems   func([]string)
	callItems map[string][]string
}

// openSessionStore opens (loading any existing) session file at path; path ""
// is memory-only.
func openSessionStore(path string) (*sessionStore, error) {
	s := &sessionStore{path: path, onDisk: -1}
	if path == "" {
		return s, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(path); err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		for {
			var e agent.Entry
			if dec.Decode(&e) != nil {
				break
			}
			if strings.HasPrefix(e.Content, blobMarker) {
				if full, ok := s.readBlob(e.Content); ok {
					e.Content = full
				} else {
					e.Content = "[dun: session blob missing]"
				}
			}
			e.Parts = s.loadMedia(e.Parts)
			s.entries = append(s.entries, sanitizeOnLoad(e))
		}
		s.entries = pairToolResults(s.entries)
	}
	return s, nil
}

// pairToolResults re-kinds any tool RESULT whose call is not in the history.
//
// The mirror image of sanitizeOnLoad's problem, and produced by it: re-kinding a
// malformed call to a notification (deliberately clearing its id) leaves the
// result behind as a `role:"tool"` message referencing a tool_call_id no
// assistant message announces — which providers reject exactly as hard as the
// poison it was rescuing the session from. A turn that dies between a call and
// its result is the other source, and dun's Harness heals that one by writing the
// missing result; this direction has no call to write, so the result becomes text.
//
// Content is preserved either way: it is real tool output the model can still use.
func pairToolResults(entries []agent.Entry) []agent.Entry {
	announced := map[string]bool{}
	for _, e := range entries {
		if e.Kind == agent.KindToolCall && e.ToolCallID != "" {
			announced[e.ToolCallID] = true
		}
	}
	for i, e := range entries {
		if e.Kind != agent.KindToolResult || e.ToolCallID == "" || announced[e.ToolCallID] {
			continue
		}
		name := e.ToolName
		if name == "" {
			name = "a tool"
		}
		entries[i] = agent.Entry{
			ID:   e.ID,
			Kind: agent.KindNotification,
			Content: fmt.Sprintf("[recovered] Output from an earlier %s call whose request is no longer "+
				"in the history:\n\n%s", name, e.Content),
			Origin:    e.Origin,
			CreatedAt: e.CreatedAt,
		}
	}
	return entries
}

// sanitizeOnLoad rescues a session poisoned by a malformed tool call.
//
// A KindToolCall whose Content is not valid JSON makes the session
// UNRESUMABLE: providers deserialize historical tool_calls to render them (the
// Qwen chat template iterates `arguments` as a mapping to emit <parameter=…>
// tags), so every request carrying that entry is rejected at parse time, before
// the model is ever reached. Measured on a real session: 19,310 chars of
// unterminated JSON, and from then on every request returned the same 500 in
// 50ms — immune to compacting the context 51x, because the poison rides in the
// history rather than the size.
//
// The content is NOT discarded. It is the model's own partial work and it is
// still intact on disk, so it is re-kinded as a notification: rendered as TEXT,
// never as arguments, so it cannot be deserialized and cannot poison anything —
// while the model can still read how far it got and continue from there.
//
// Sessions written before the append-time check (harness) are the reason this
// exists; new ones never store such an entry in the first place.
func sanitizeOnLoad(e agent.Entry) agent.Entry {
	if e.Kind != agent.KindToolCall || json.Valid([]byte(e.Content)) {
		return e
	}
	name := e.ToolName
	if name == "" {
		name = "a tool"
	}
	return agent.Entry{
		ID:   e.ID,
		Kind: agent.KindNotification,
		Content: fmt.Sprintf(
			"[recovered] An earlier call to %s never completed — its arguments were cut off "+
				"and are not valid JSON, so the call was never executed (%d characters were "+
				"produced). Continue from where it stopped, with SMALLER writes.\n\n"+
				"Tail of what it had written:\n```\n%s\n```",
			name, len(e.Content), salvageTail(e.Content)),
		// ToolCallID/ToolName deliberately cleared: with them set this would
		// still correlate as half of a tool exchange whose result never exists.
		Origin:    e.Origin,
		CreatedAt: e.CreatedAt,
	}
}

// Loaded reports how many entries were restored from an existing session.
func (s *sessionStore) Loaded() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// tagDocs marks aggregated proactive-RAG notifications (see notify.go), routed
// to the structured onDocs UI path instead of the plain onNotify.
const tagDocs = "docs"

// tagIdleCheck is agentkit's tag on the turn-end check's notification
// (Session.OnIdle, agent/session.go). It is addressed to the model: no
// onNotify ping, and no transcript row in the history the UI shows — the
// history carries it as a meta_note item, a minor chip that opens to it.
const tagIdleCheck = "idle_check"

// modelsNote reports whether a notification is addressed to the model only:
// agentkit's turn-end check, and its empty-reply repair note ("Your last
// reply was empty … Reply again.", agent.EmptyReplyTag). No onNotify ping,
// and never a transcript row: the history carries them as meta_note items,
// which clients show as a minor chip — and onMetaNote carries the same to a
// live UI, so the chip is there while the session runs, not only after a
// reconnect. The transcript and the model input keep them.
//
// agent.MalformedCallTag is the same kind: the repair note for a round the
// provider ended with MALFORMED_FUNCTION_CALL and no text or call.
func modelsNote(tag string) bool {
	return tag == tagIdleCheck || tag == agent.EmptyReplyTag || tag == agent.MalformedCallTag
}

// blobMarker prefixes a ref where an entry's content was extracted to a blob.
// It leads with NUL so it can't collide with real tool output or prose.
const blobMarker = "\x00dun-blob:"

// blobThreshold: contents larger than this are extracted to a blob rather than
// inlined. Below it, a separate file costs more than it saves.
const blobThreshold = 8 << 10 // 8 KiB

func (s *sessionStore) blobsDir() string { return filepath.Join(filepath.Dir(s.path), "blobs") }

// writeBlob stores content by hash and returns its ref; content-addressed so an
// identical read is written once. ok=false → caller inlines the content instead.
func (s *sessionStore) writeBlob(content string) (ref string, ok bool) {
	sum := sha256.Sum256([]byte(content))
	name := hex.EncodeToString(sum[:])
	if os.MkdirAll(s.blobsDir(), 0o700) != nil {
		return "", false
	}
	path := filepath.Join(s.blobsDir(), name+".blob")
	if _, err := os.Stat(path); err != nil { // write once
		if fsutil.WriteAtomic(path, []byte(content), 0o600) != nil {
			return "", false
		}
	}
	return blobMarker + name, true
}

// readBlob resolves a ref back to its content; ok=false if the blob is gone.
func (s *sessionStore) readBlob(ref string) (string, bool) {
	name := strings.TrimPrefix(ref, blobMarker)
	data, err := os.ReadFile(filepath.Join(s.blobsDir(), name+".blob"))
	if err != nil {
		return "", false
	}
	return string(data), true
}

// flushLocked rewrites the session file from entries, extracting oversized
// contents to blobs. The range copies each Entry, so swapping Content for a ref
// touches only the on-disk form — in-memory entries keep full content. Caller
// holds mu.
func (s *sessionStore) flushLocked() {
	if s.path == "" {
		return
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, e := range s.entries {
		s.encodeLocked(enc, e)
	}
	if fsutil.WriteAtomic(s.path, b.Bytes(), 0o600) != nil { // atomic replace
		s.onDisk = -1
		return
	}
	s.onDisk, s.diskSize = len(s.entries), int64(b.Len())
}

// encodeLocked writes e's line as the file holds it: content over
// blobThreshold as a blob ref, media parts as refs (storemedia.go). e is a
// copy, so the in-memory entry keeps its data. Both write paths encode
// through it, so an appended line and a rewritten one are the same bytes.
func (s *sessionStore) encodeLocked(enc *json.Encoder, e agent.Entry) {
	if len(e.Content) > blobThreshold {
		if ref, ok := s.writeBlob(e.Content); ok {
			e.Content = ref
		}
	}
	e.Parts = s.saveMedia(e.Parts)
	_ = enc.Encode(e)
}

// appendLocked persists the entry just appended to entries, whose line
// (enterLocked's) is line: added to the file when it holds exactly the
// entries before it (onDisk), else the full rewrite. Caller holds mu.
func (s *sessionStore) appendLocked(line []byte) {
	if s.path == "" {
		return
	}
	n := len(s.entries)
	if n == 0 || s.onDisk != n-1 {
		s.flushLocked()
		return
	}
	b := bytes.NewBuffer(line)
	// No O_CREATE: a missing file does not hold entries[:n-1].
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		s.flushLocked()
		return
	}
	if st, err := f.Stat(); err != nil || st.Size() != s.diskSize {
		f.Close() // changed under us: truncated, replaced or appended to
		s.flushLocked()
		return
	}
	_, werr := f.Write(b.Bytes())
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		s.flushLocked() // the rewrite replaces a torn line, if one was left
		return
	}
	s.onDisk, s.diskSize = n, s.diskSize+int64(b.Len())
}

// ── agent.Store ────────────────────────────────────────────────────

func (s *sessionStore) ClaimPending(_ context.Context, _ string, _ int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.unclaimed
	s.unclaimed = 0
	return n, nil
}

func (s *sessionStore) Append(_ context.Context, _ string, e agent.Entry) error {
	s.mu.Lock()
	if e.Kind == agent.KindToolResult && s.suspended[e.ToolCallID] {
		// The call's question waits for the next engine (replay.go): its
		// result is that question's answer, not this one.
		s.mu.Unlock()
		return nil
	}
	s.entries = append(s.entries, e)
	if e.Kind == agent.KindToolCall {
		s.toolCalls++
	}
	s.queueCommitLocked(e, s.enterAppendLocked(e, s.itemsForCallLocked(e)...))
	cb := s.onNotify
	mn := s.onMetaNote
	s.seq++
	seq, onEntry, onResult, onRecord := s.seq, s.onEntry, s.onToolResult, s.onRecord
	s.mu.Unlock()
	s.itemsDone()
	if onEntry != nil {
		onEntry(e, seq)
	}
	if onRecord != nil {
		onRecord(e)
	}
	if e.Kind == agent.KindToolResult && onResult != nil {
		onResult(e)
	}
	// Docs notifications drive a structured UI path (onDocs); skip the plain
	// ping. The turn-end check and the empty-reply repair are the model's:
	// the plain ping never carries them, but onMetaNote does, tag and all,
	// so a live UI draws the chip the replay's history items draw.
	if e.Kind == agent.KindNotification && e.Tag != tagDocs {
		if modelsNote(e.Tag) {
			if mn != nil {
				mn(e.Tag, e.Content)
			}
		} else if cb != nil {
			cb(e.Content)
		}
	}
	s.deliverCommits()
	return nil
}

// toolCallsNow is toolCalls.
func (s *sessionStore) toolCallsNow() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolCalls
}

func (s *sessionStore) Context(_ context.Context, _ string) ([]agent.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contextLocked(), nil
}

// setOnRecord installs the ledger hook (see onRecord).
func (s *sessionStore) setOnRecord(fn func(agent.Entry)) {
	s.mu.Lock()
	s.onRecord = fn
	s.mu.Unlock()
}

// setOnEntry installs the entry hook (see onEntry).
func (s *sessionStore) setOnEntry(fn func(agent.Entry, uint64)) {
	s.mu.Lock()
	s.onEntry = fn
	s.mu.Unlock()
}

func (s *sessionStore) contextLocked() []agent.Entry {
	out := make([]agent.Entry, 0, len(s.entries))
	for _, e := range s.entries {
		// A recap citation is a note to whoever reads the log, not conversation:
		// it is persisted, and it never reaches the model or the scrollback. A
		// pointer to removed churn that itself cost context would be absurd.
		// A recorded turn error is the same shape of thing for the same reason
		// (see kindTurnError).
		// The person's commands (usercommand.go) are theirs: kept, replayed
		// to them, never the model's. So is a delivered message (delivery.go):
		// the model read it inside the tool result that carried it.
		if e.Kind == kindRecap || e.Kind == kindTurnError || e.Kind == kindCommand || e.Kind == kindDelivered {
			continue
		}
		out = append(out, e)
	}
	return out
}

// raw is every entry, the log's own marks too (/session-review).
func (s *sessionStore) raw() []agent.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agent.Entry(nil), s.entries...)
}

// History is the conversation as the person sees it on resume: Context, and
// the commands they ran (kindCommand).
func (s *sessionStore) History() []agent.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]agent.Entry, 0, len(s.entries))
	for _, e := range s.entries {
		if e.Kind == kindRecap || e.Kind == kindTurnError {
			continue
		}
		out = append(out, e)
	}
	return out
}

// lastReplyID is the id of the newest reply since the newest user message
// (the turn's own), or "" when that turn wrote none.
func (s *sessionStore) lastReplyID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.entries) - 1; i >= 0; i-- {
		switch s.entries[i].Kind {
		case agent.KindAssistant:
			if strings.TrimSpace(s.entries[i].Content) != "" {
				return s.entries[i].ID
			}
		case agent.KindUser:
			if turnInput(s.entries[i]) { // a mid-turn message is inside the turn (midreply.go)
				return ""
			}
		}
	}
	return ""
}

// lastRoundEntry is the newest entry a round wrote (a reply, a tool call or
// result) or the newest user message, notifications skipped: an aside can
// land between a reply and the idle check that reads it.
func (s *sessionStore) lastRoundEntry() (agent.Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.entries) - 1; i >= 0; i-- {
		switch s.entries[i].Kind {
		case agent.KindAssistant, agent.KindToolCall, agent.KindToolResult, agent.KindUser:
			return s.entries[i], true
		}
	}
	return agent.Entry{}, false
}

// recap replaces a span of the conversation with one entry and records a
// citation.
//
// Built on the same primitive as Compact — drop a set, insert a marker, rewrite
// the file atomically — because it is the same operation with a different
// author: the model writes this summary instead of a summarizer LLM.
func (s *sessionStore) recap(subsumes []agent.Entry, replacement, citation agent.Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[string]bool{}
	for _, e := range subsumes {
		drop[e.ID] = true
	}
	kept := s.entries[:0:0]
	inserted := false
	for _, e := range s.entries {
		if drop[e.ID] {
			// The replacement takes the position of the first entry it replaces,
			// so the conversation keeps its shape: what came before is still
			// before it, and the live tool call still follows.
			if !inserted {
				kept = append(kept, replacement, citation)
				inserted = true
			}
			continue
		}
		kept = append(kept, e)
	}
	if !inserted {
		kept = append(kept, replacement, citation)
	}
	s.entries = kept
	s.enterLocked(replacement)
	s.enterLocked(citation)
	s.flushLocked()
}

func (s *sessionStore) Compact(_ context.Context, _ string, c agent.Compaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	subsumed := map[string]bool{}
	for _, e := range c.Subsumes {
		subsumed[e.ID] = true
	}
	kept := s.entries[:0:0]
	for _, e := range s.entries {
		if !subsumed[e.ID] {
			kept = append(kept, e)
		}
	}
	s.entries = append(kept, c.Marker)
	s.enterLocked(c.Marker)
	s.flushLocked()
	return nil
}

// reRoot drops the given entries and inserts one marker at the FRONT of the
// history — the rescue variant of Compact, whose marker goes to the end. The
// folded prefix becomes "what happened earlier", so it must read BEFORE the
// surviving tail; a marker appended after it would float newer than the live
// conversation and reorder the tail behind its own summary.
func (s *sessionStore) reRoot(_ context.Context, subsumes []agent.Entry, marker agent.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[string]bool{}
	for _, e := range subsumes {
		drop[e.ID] = true
	}
	kept := s.entries[:0:0]
	for _, e := range s.entries {
		if !drop[e.ID] {
			kept = append(kept, e)
		}
	}
	s.entries = append([]agent.Entry{marker}, kept...)
	s.enterLocked(marker)
	s.flushLocked()
	return nil
}

// dropTagged removes every entry carrying tag and reports how many went.
//
// The only deletion in this store that is not a fold. It exists for entries
// whose usefulness EXPIRES rather than being summarized: an overflow hint tells
// the model why its last response was cut off, and once a round completes
// without being cut, that is no longer true of anything. Leaving it in place
// costs context and, worse, keeps instructing the model to be brief long after
// the reason has gone.
//
// Nothing that carries WORK is ever dropped this way — see the tags it is called
// with, all of them machinery talking about itself.
func (s *sessionStore) dropTagged(tag string) int {
	if tag == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.entries[:0:0]
	dropped := 0
	for _, e := range s.entries {
		if e.Tag == tag {
			dropped++
			continue
		}
		kept = append(kept, e)
	}
	if dropped == 0 {
		return 0
	}
	s.entries = kept
	s.flushLocked()
	return dropped
}

// replaceContents swaps the content of the given entries in place (ID →
// new content) and reports how many it changed. Position, kind and pairing are
// untouched, so a tool result stays paired with its call.
func (s *sessionStore) replaceContents(repl map[string]string) int {
	if len(repl) == 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.entries {
		if c, ok := repl[s.entries[i].ID]; ok {
			s.entries[i].Content = c
			n++
		}
	}
	if n > 0 {
		s.flushLocked()
	}
	return n
}

// setText makes an entry plain text: content replaced, parts dropped. It
// is how a message whose images the model refused becomes the described
// version of itself, in place.
func (s *sessionStore) setText(id, content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries[i].Content, s.entries[i].Parts = content, nil
			s.flushLocked()
			return
		}
	}
}

// dropEntry removes one entry: a message that turned out not to be
// sendable, which the user gets back instead. The record gets a drop line:
// the entry is not the session's.
func (s *sessionStore) dropEntry(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.entries[:0:0]
	for _, e := range s.entries {
		if e.ID != id {
			kept = append(kept, e)
		}
	}
	if len(kept) < len(s.entries) {
		s.markLocked(recordMark{Mark: markDrop, Entry: id})
	}
	s.entries = kept
	s.flushLocked()
}

// docsEntries returns the content of the proactive-RAG entries still in
// history — the ones the next round re-sends. A fold removes entries from
// s.entries, so what is here is exactly what has not been compacted away.
func (s *sessionStore) docsEntries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.entries {
		if e.Tag == tagDocs {
			out = append(out, e.Content)
		}
	}
	return out
}

// Reset clears all entries, starting a fresh session log under the same id:
// the provider sees an empty conversation, the session's servers are not
// touched. The cleared transcript is kept beside it as
// "<id>.cleared.<time>.jsonl" (USER 2026-11-04) — a sidecar, so it is not
// listed as a session and goes with the session when that is removed. Blobs
// are content-addressed and never collected, so its refs stay readable.
// The record gets a cleared line naming it, and goes on (record.go).
func (s *sessionStore) Reset() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cleared := ""
	if s.path != "" && len(s.entries) > 0 {
		cleared = clearedPath(s.path, time.Now())
		_ = os.Rename(s.path, cleared)
	}
	name := ""
	if cleared != "" {
		name = filepath.Base(cleared)
	}
	s.markLocked(recordMark{Mark: markCleared, File: name})
	if p := s.editsPath(); p != "" {
		_ = os.Remove(p) // its calls went with the transcript (fileedits.go)
	}
	s.entries = nil
	s.unclaimed = 0
	s.flushLocked()
	return cleared
}

// clearedPath is where Reset keeps the transcript it clears: "<id>.jsonl" →
// "<id>.cleared.20261104T153000.jsonl".
func clearedPath(path string, at time.Time) string {
	return strings.TrimSuffix(path, ".jsonl") + ".cleared." + at.Format("20060102T150405") + ".jsonl"
}

// ── inbox helpers ──────────────────────────────────────────────────

// publish appends an entry AND marks it a pending inbox arrival (a user message
// injected into the conversation).
func (s *sessionStore) publish(e agent.Entry, items ...string) {
	s.mu.Lock()
	s.entries = append(s.entries, e)
	s.unclaimed++
	s.queueCommitLocked(e, s.enterAppendLocked(e, append(items, s.itemsForCallLocked(e)...)...))
	s.seq++
	seq, onEntry, onResult := s.seq, s.onEntry, s.onToolResult
	s.mu.Unlock()
	s.itemsDone()
	if onEntry != nil {
		onEntry(e, seq)
	}
	if e.Kind == agent.KindToolResult && onResult != nil {
		onResult(e)
	}
	s.deliverCommits()
}

// appendSilent adds an entry WITHOUT marking it an inbox arrival and without
// the onNotify ping: the model reads it in the next turn's context, but its
// presence is not a reason to run one, and the UI already said its piece when
// the thing happened. This is what keeps a tool-set aside from costing a whole
// turn (see Harness.Aside).
func (s *sessionStore) appendSilent(e agent.Entry, items ...string) {
	s.mu.Lock()
	s.entries = append(s.entries, e)
	s.queueCommitLocked(e, s.enterAppendLocked(e, append(items, s.itemsForCallLocked(e)...)...))
	s.seq++
	seq, onEntry := s.seq, s.onEntry
	s.mu.Unlock()
	s.itemsDone()
	if onEntry != nil {
		onEntry(e, seq)
	}
	s.deliverCommits()
}

// pending reports how many inbox arrivals have not been claimed by a turn.
// A driver uses this to avoid running a turn with nothing new to say: an
// empty turn appends a second assistant message after the previous one, and
// a provider that rejects consecutive trailing assistant messages then fails
// the NEXT request ("cannot have 2 or more assistant messages at the end").
func (s *sessionStore) pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unclaimed
}

func (s *sessionStore) notifyCallback() func(string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.onNotify
}

// salvageTailChars bounds how much of a cut-off tool call is re-injected. The
// whole entry rides in EVERY subsequent prompt, so preserving all of it would
// re-spend the context that the oversized write already cost — measured: a
// 19,310-char argument became a 19,545-char message on every turn.
//
// The TAIL is what matters: the model wrote the beginning and can see it in its
// own file; what it cannot infer is where it stopped.
const salvageTailChars = 1500

// salvageTail unwraps the argument envelope and returns the end of the payload.
//
// Raw arguments are a JSON object with escaped newlines
// ({"node":"…","newText":"package com…\n\n…"}), which is the wrong shape to hand
// back: the model would have to unescape its own file before continuing it.
// When the envelope is a truncated object with a string field, the field's text
// is unescaped and returned; otherwise the raw tail is, which is still better
// than nothing.
func salvageTail(args string) string {
	payload := args
	// The cut-off value is the LAST string field that never closed; take
	// everything after its opening quote.
	if i := strings.LastIndex(args, `":"`); i >= 0 {
		payload = args[i+3:]
	}
	payload = strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\"`, `"`, `\\`, `\`).Replace(payload)
	if len(payload) > salvageTailChars {
		payload = "…" + payload[len(payload)-salvageTailChars:]
	}
	return payload
}

// suspend marks call id's question as cut by the engine's stop: its result
// is not recorded (replay.go).
func (s *sessionStore) suspend(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suspended == nil {
		s.suspended = map[string]bool{}
	}
	s.suspended[id] = true
}

func (s *sessionStore) anySuspended() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.suspended) > 0
}

func (s *sessionStore) isSuspended(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.suspended[id]
}

// committed is an entry the record took, and its seq, for onCommit.
type committed struct {
	e   agent.Entry
	seq uint64
}

// setOnCommit installs the commit hook (see onCommit).
func (s *sessionStore) setOnCommit(fn func(agent.Entry, uint64)) {
	s.mu.Lock()
	s.onCommit = fn
	s.mu.Unlock()
}

// queueCommitLocked queues e's commit when the record took it (seq > 0)
// and a hook wants it. Caller holds mu.
func (s *sessionStore) queueCommitLocked(e agent.Entry, seq uint64) {
	if seq > 0 && s.onCommit != nil {
		s.commits = append(s.commits, committed{e, seq})
	}
}

// deliverCommits calls onCommit for each queued commit, in queue order.
// Called outside mu.
func (s *sessionStore) deliverCommits() {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	for {
		s.mu.Lock()
		if len(s.commits) == 0 {
			s.mu.Unlock()
			return
		}
		c, fn := s.commits[0], s.onCommit
		s.commits = s.commits[1:]
		s.mu.Unlock()
		if fn != nil {
			fn(c.e, c.seq)
		}
	}
}
