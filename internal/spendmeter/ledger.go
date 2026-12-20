package spendmeter

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/fsutil"
)

// The spend ledger: what every session and sub-agent on this machine spent,
// one line per response that reported a cost, under $DUN_HOME/spend/.
//
//	{"t":"2026-10-23T14:02:11Z","provider":"work","key":"9f86d081884c7d65","model":"chat-standard","cost":0.0042,"cur":"USD","session":"…","turn":3}
//
// session and turn say whose spend it was: the session id, and how many of
// its turns had ended (Meter.EndTurn) when the response came. An engine that
// starts on the session again seeds the session's money from them
// (SessionEntries, Meter.Seed), so an engine restart or a model switch does
// not start it at 0. Lines from before the fields carry neither: they count
// toward the machine's totals and no session's.
//
// key is a FINGERPRINT of the API key (the first 8 bytes of its SHA-256, in
// hex) — never the key. It tells two keys on one provider apart, which is
// what a key budget is per; it cannot be turned back into the key.
//
// Safe across processes without a lock: every writer opens the file
// O_APPEND and writes one whole line in one write(2), and a line is held
// under ledgerLineMax (< PIPE_BUF, 4096), so on a local filesystem two
// writers' lines interleave whole, never torn. A reader that meets a partial
// last line (a write in flight) leaves it for the next read.
//
// Size: one file per month (spend-YYYY-MM.jsonl), so no file grows past a
// month of responses — about 150 bytes a line, so 10,000 responses a day
// is ~45 MB a month. Summary reads every month (the all-time total needs
// them), each file only past what it read last time. Old months are never
// deleted by dun; deleting one only takes it out of the totals.

const ledgerLineMax = 1024

// Entry is one ledger line.
type Entry struct {
	Time     time.Time `json:"t"`
	Provider string    `json:"provider"`
	Key      string    `json:"key,omitempty"`
	Model    string    `json:"model"`
	Cost     float64   `json:"cost"`
	Currency string    `json:"cur,omitempty"`
	Session  string    `json:"session,omitempty"`
	Turn     int       `json:"turn,omitempty"`
	// Conversation is the conversation that asked for the response
	// (the session's conversation id, e.g. "<session>.c1"), and Child
	// the sub-agent that asked it ("child#2", nested "child#1.2"):
	// empty for the session's own rounds. Set from the response's
	// trace id by the meter's attributor (SetAttributor); lines
	// written before attribution carry neither.
	Conversation string `json:"conversation,omitempty"`
	Child        string `json:"child,omitempty"`
}

// KeyFingerprint is what the ledger stores for a key: never the key.
// "" for no key.
func KeyFingerprint(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// Ledger appends to and sums the ledger in dir.
type Ledger struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	read  map[string]int64                         // file → bytes consumed
	days  map[string]map[string]float64            // "2006-01-02" (local) → currency → amount
	model map[string]map[string]map[string]float64 // "2006-01" → model → currency → amount
	hours map[string]map[int64]map[string]float64  // key fingerprint → unix hour → currency → amount
	total map[string]float64                       // currency → amount, all time
}

// NewLedger is the ledger in dir ($DUN_HOME/spend).
func NewLedger(dir string) *Ledger {
	return &Ledger{dir: dir, now: time.Now, read: map[string]int64{},
		days: map[string]map[string]float64{}, model: map[string]map[string]map[string]float64{},
		hours: map[string]map[int64]map[string]float64{}, total: map[string]float64{}}
}

func (l *Ledger) file(t time.Time) string {
	return filepath.Join(l.dir, "spend-"+t.UTC().Format("2006-01")+".jsonl")
}

// Append writes one entry as one line, in one write.
func (l *Ledger) Append(e Entry) error {
	if l == nil {
		return nil
	}
	clipField := func(s string) string {
		if len(s) > 200 {
			return s[:200]
		}
		return s
	}
	e.Provider, e.Model, e.Currency = clipField(e.Provider), clipField(e.Model), clipField(e.Currency)
	e.Session, e.Conversation, e.Child = clipField(e.Session), clipField(e.Conversation), clipField(e.Child)
	if e.Time.IsZero() {
		e.Time = l.now()
	}
	e.Time = e.Time.UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if len(b) > ledgerLineMax {
		return nil // cannot happen with the fields clipped; never write a line that could tear
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.file(e.Time), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// Summary is the ledger's totals as of one moment, by currency.
type Summary struct {
	// Hour is since the hour began (local); Total is all time.
	Hour, Today, Week, Month, Year, Total map[string]float64
	// Interval is every key's spend since the interval began (Summary's
	// since), counted from the start of that hour.
	Interval map[string]float64
	// ByModel is this month's spend by model.
	ByModel map[string]map[string]float64
	// Last24h is the trailing 24 hours' spend of the key asked about.
	Last24h map[string]float64
	Entries bool // the ledger has any line at all this year
}

// Summary scans what was appended since the last call (by any process) and
// sums the periods around now: this hour, today (since local midnight), this
// week (since Monday), this month, this year, all time, the interval since
// `since` (zero: none); key's trailing 24 hours.
func (l *Ledger) Summary(key string, since time.Time) Summary {
	if l == nil {
		return Summary{}
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.scan(now)
	loc := now.Location()
	y, mo, d := now.Date()
	today := time.Date(y, mo, d, 0, 0, 0, 0, loc)
	week := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	month := time.Date(y, mo, 1, 0, 0, 0, 0, loc)
	year := time.Date(y, 1, 1, 0, 0, 0, 0, loc)
	s := Summary{Hour: map[string]float64{}, Today: map[string]float64{}, Week: map[string]float64{},
		Month: map[string]float64{}, Year: map[string]float64{}, Total: map[string]float64{},
		Interval: map[string]float64{}, ByModel: map[string]map[string]float64{}, Last24h: map[string]float64{}}
	add := func(m map[string]float64, by map[string]float64) {
		for c, v := range by {
			m[c] += v
		}
	}
	for day, by := range l.days {
		t, err := time.ParseInLocation("2006-01-02", day, loc)
		if err != nil || t.After(today) {
			continue
		}
		if !t.Before(year) {
			s.Entries = true
			add(s.Year, by)
		}
		if !t.Before(month) {
			add(s.Month, by)
		}
		if !t.Before(week) {
			add(s.Week, by)
		}
		if !t.Before(today) {
			add(s.Today, by)
		}
	}
	for mname, by := range l.model[now.Format("2006-01")] {
		s.ByModel[mname] = map[string]float64{}
		add(s.ByModel[mname], by)
	}
	from := now.Add(-24*time.Hour).Unix() / 3600
	for h, by := range l.hours[key] {
		if h >= from {
			add(s.Last24h, by)
		}
	}
	add(s.Total, l.total)
	thisHour := now.Unix() / 3600
	for _, hh := range l.hours {
		for h, by := range hh {
			if h == thisHour {
				add(s.Hour, by)
			}
			if !since.IsZero() && h >= since.Unix()/3600 {
				add(s.Interval, by)
			}
		}
	}
	return s
}

// SessionEntries is every ledger line of session id: what an engine that
// starts on the session again seeds its money from. A full read of every
// month, apart from Summary's incremental one, because a seed is a snapshot
// of what was spent before this process; what the process spends later is
// already in its meter. Once per engine start. nil for id "".
func (l *Ledger) SessionEntries(id string) []Entry {
	if l == nil || id == "" {
		return nil
	}
	q, _ := json.Marshal(id)
	needle := `"session":` + string(q)
	files, _ := filepath.Glob(filepath.Join(l.dir, "spend-*.jsonl"))
	var out []Entry
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		r := bufio.NewReader(f)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				break // EOF, or a line still being written
			}
			if !strings.Contains(line, needle) {
				continue
			}
			var e Entry
			if json.Unmarshal([]byte(strings.TrimSpace(line)), &e) == nil && !e.Time.IsZero() && e.Session == id {
				out = append(out, e)
			}
		}
		f.Close()
	}
	return out
}

// scan reads every month's file, each from where it stopped.
func (l *Ledger) scan(now time.Time) {
	files, _ := filepath.Glob(filepath.Join(l.dir, "spend-*.jsonl"))
	for _, f := range files {
		l.scanFile(f, now)
	}
}

func (l *Ledger) scanFile(path string, now time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	off := l.read[path]
	if st, err := f.Stat(); err != nil || st.Size() < off {
		return // shrank: someone edited it; leave what was read
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReader(f)
	loc := now.Location()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return // EOF, or a line still being written: read it next time
		}
		off += int64(len(line))
		l.read[path] = off
		var e Entry
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &e) != nil || e.Time.IsZero() {
			continue
		}
		lt := e.Time.In(loc)
		l.total[e.Currency] += e.Cost
		bump(l.days, lt.Format("2006-01-02"), e.Currency, e.Cost)
		mm := l.model[lt.Format("2006-01")]
		if mm == nil {
			mm = map[string]map[string]float64{}
			l.model[lt.Format("2006-01")] = mm
		}
		bump(mm, e.Model, e.Currency, e.Cost)
		hh := l.hours[e.Key]
		if hh == nil {
			hh = map[int64]map[string]float64{}
			l.hours[e.Key] = hh
		}
		bump(hh, e.Time.Unix()/3600, e.Currency, e.Cost)
	}
}

func bump[K comparable](m map[K]map[string]float64, k K, cur string, v float64) {
	by := m[k]
	if by == nil {
		by = map[string]float64{}
		m[k] = by
	}
	by[cur] += v
}

// Source is who a client's responses are billed to: the ledger's
// provider, key fingerprint and model; Role is which client it is (RoleMain,
// RoleModel, RoleVision), for the round stats (roundstats.go).
type Source struct {
	Provider, Key, Model string
	Role                 string
}

// A client's role: the session's own model, a model a sub-agent or side
// call named (the per-model cache), or the vision fallback.
const (
	RoleMain   = "main"
	RoleModel  = "model"
	RoleVision = "vision"
)

// SetAttributor names the conversation and child that asked for each
// response, from its usage (its trace id: the child, and the
// conversation the root harness is in). NoteAs stamps a costed
// response's ledger line with what it returns; with no attributor, or
// an empty return, the line carries neither field. One hook; a later
// call replaces it. The attributor runs off the meter's lock.
func (m *Meter) SetAttributor(f func(u llm.Usage) (conversation, child string)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.attributor = f
	m.mu.Unlock()
}

// SetRoundHook gives every response, with its source, to f as well: the root
// session's round stats (Harness.noteRound). One hook; a later call replaces
// it.
func (m *Meter) SetRoundHook(f func(Source, llm.Usage)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onRound = f
	m.mu.Unlock()
}

// SetLedger points the meter at a ledger; key is the session's key
// fingerprint (for the trailing-24-hour rate against its budget).
func (m *Meter) SetLedger(l *Ledger, key string) {
	if m == nil {
		return
	}
	// The key's last budget, until this session reads its own.
	b, at, ok := l.LoadKeyBudget(key)
	m.mu.Lock()
	m.ledger, m.ledgerKey = l, key
	if ok && !m.budget.Reported {
		m.budget, m.budgetAt = b, at
	}
	m.mu.Unlock()
}

// NoteAs is the llm.Client.OnUsage hook for a client billed to src: Note,
// and a ledger line when the response reported a cost. A response on another
// key than the session's (a child on another provider, a vision model) counts
// toward the session's spend, but its key's budget and limits are not the
// session key's, so they are left out.
func (m *Meter) NoteAs(src Source) func(u llm.Usage) {
	return func(u llm.Usage) {
		if m == nil {
			return
		}
		m.mu.Lock()
		hook, own := m.onRound, src.Key == m.ledgerKey
		attributor := m.attributor
		m.mu.Unlock()
		noted := u
		if !own {
			noted.Limits, noted.KeyBudget = llm.RateLimits{}, llm.KeyBudget{}
		}
		m.Note(noted)
		if hook != nil {
			hook(src, u)
		}
		if !u.Cost.Reported {
			return
		}
		m.mu.Lock()
		l, now, sess, turn := m.ledger, m.now(), m.sessionID, m.ended
		m.addModel(src.Model, u.Cost.Currency, u.Cost.Amount)
		m.mu.Unlock()
		var conversation, child string
		if attributor != nil {
			conversation, child = attributor(u)
		}
		_ = l.Append(Entry{Time: now, Provider: src.Provider, Key: src.Key, Model: src.Model,
			Cost: u.Cost.Amount, Currency: u.Cost.Currency, Session: sess, Turn: turn,
			Conversation: conversation, Child: child})
	}
}

// The key's last budget read, kept beside the ledger per key fingerprint
// (key-<fp>.json), so a session shows what the key had left before its own
// first read lands (USER 2026-10-29: "on splash, we should show the last
// known spend details"). It carries when it was read: shown, it is dated.
type savedKeyBudget struct {
	Budget llm.KeyBudget `json:"budget"`
	At     time.Time     `json:"at"`
}

func (l *Ledger) keyFile(fp string) string { return filepath.Join(l.dir, "key-"+fp+".json") }

// SaveKeyBudget keeps b, read at at, as key fp's last budget.
func (l *Ledger) SaveKeyBudget(fp string, b llm.KeyBudget, at time.Time) error {
	if l == nil || fp == "" || !b.Reported {
		return nil
	}
	data, err := json.Marshal(savedKeyBudget{Budget: b, At: at.UTC()})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(l.keyFile(fp), append(data, '\n'), 0o600)
}

// LoadKeyBudget is key fp's last budget and when it was read.
func (l *Ledger) LoadKeyBudget(fp string) (llm.KeyBudget, time.Time, bool) {
	if l == nil || fp == "" {
		return llm.KeyBudget{}, time.Time{}, false
	}
	b, err := os.ReadFile(l.keyFile(fp))
	if err != nil {
		return llm.KeyBudget{}, time.Time{}, false
	}
	var s savedKeyBudget
	if json.Unmarshal(b, &s) != nil || !s.Budget.Reported {
		return llm.KeyBudget{}, time.Time{}, false
	}
	return s.Budget, s.At, true
}
