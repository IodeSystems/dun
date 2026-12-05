package foldfix

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FromEvents cuts a fixture from a trial's engine event log (agent/dun.jsonl)
// just before its cut-th fold (1-based: the cut-th "compacting" start). The
// numbers come from the log's settings event and, when stderrPath is not "",
// from dun's stderr beside it (the window, the response's reserve, the
// measured chars/token and per-request overhead at the cut).
//
// The event log is what the engine SHOWED, not the session store, so the
// history is rebuilt, and these are not carried as they were (each fixture's
// Trimmed says which applied):
//
//   - An earlier fold's summary: the compaction event carries its size, not
//     its text. The fold is replayed as a marker of that size whose text says
//     it is a stand-in, over the oldest entries it subsumed (the first user
//     message is kept, as the Shaper pins it).
//   - A recap's replacement: rebuilt from the recap event's detail (the
//     summary the model wrote), over everything since the latest user
//     message, which is what the recap tool replaces; its stub lines and
//     result files are not in the log.
//   - Asides, notices and repair prompts the engine added to the history:
//     notification events are not history entries, and the others are not
//     logged at all. Dropped.
//   - Reasoning: not part of the history a fold reads. Dropped.
//   - A tool result over maxResultChars: cut to its head and tail, as the
//     Shaper renders it (agent.DefaultMaxToolResultChars).
//   - IDs and times: made up, in log order.
//
// What would carry them exactly: DUN_FOLD_DUMP (harness/foldfixdump.go).
func FromEvents(path, stderrPath string, cut int) (*Fixture, error) {
	f := &Fixture{V: Version, Source: path, CharsPerToken: 4}
	// The numbers first: a replayed fold's stand-in is sized with the ratio.
	if stderrPath != "" {
		at, err := cutTime(path, cut)
		if err != nil {
			return nil, err
		}
		if err := readStderr(f, stderrPath, at); err != nil {
			f.Trimmed = append(f.Trimmed, "stderr not read: "+err.Error())
		}
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	b := &rebuild{f: f}
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	starts := 0
	for sc.Scan() {
		var ev map[string]any
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		typ, _ := ev["type"].(string)
		if typ == "compacting" && ev["phase"] == "start" {
			starts++
			if starts == cut {
				f.At, _ = ev["ts"].(string)
				f.Note = b.outcome(sc, cut)
				break
			}
			continue
		}
		b.event(typ, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if starts < cut {
		return nil, fmt.Errorf("%s: %d folds, no fold %d", path, starts, cut)
	}
	b.flush()
	if f.Budget == 0 && f.Window > 0 {
		f.Budget = f.Window - f.Reserve - f.Overhead
	}
	b.note()
	return f, nil
}

// maxResultChars is the most of one tool result a fixture keeps: the Shaper
// renders no more of one (agent.DefaultMaxToolResultChars).
const maxResultChars = 64_000

type rebuild struct {
	f       *Fixture
	n       int64
	text    strings.Builder // the round's assistant text so far
	folds   int
	recaps  int
	notes   int
	cutRes  int
	reasons int
}

func (b *rebuild) add(kind, content, tool, callID string) {
	b.n++
	b.f.Entries = append(b.f.Entries, Entry{ID: fmt.Sprintf("e%d", b.n), Kind: kind, Content: content,
		ToolName: tool, ToolCallID: callID, CreatedAt: b.n})
}

// flush writes the round's assistant text as an entry.
func (b *rebuild) flush() {
	if s := b.text.String(); strings.TrimSpace(s) != "" {
		b.add("assistant", s, "", "")
	}
	b.text.Reset()
}

func (b *rebuild) event(typ string, ev map[string]any) {
	str := func(k string) string { s, _ := ev[k].(string); return s }
	switch typ {
	case "settings":
		if c, ok := ev["context"].(map[string]any); ok {
			if n, ok := c["max"].(float64); ok {
				b.f.Window = int(n)
			}
			if n, ok := c["compactBuffer"].(float64); ok {
				b.f.Reserve = int(n) + 2048 // outputMargin (harness/outbudget.go)
			}
			if n, ok := c["toolLod"].(float64); ok {
				b.f.LODChars = int(n)
			}
		}
		if ts, ok := ev["tiers"].([]any); ok {
			for _, t := range ts {
				m, _ := t.(map[string]any)
				if m["role"] == "fold" {
					b.f.Effort, _ = m["effective"].(string)
				}
			}
		}
	case "user":
		b.flush()
		b.add("user", str("content"), "", "")
		b.f.Ask, b.f.Later = str("content"), nil // the latest user message is the ask
	case "token":
		b.text.WriteString(str("text"))
	case "reasoning":
		b.reasons++
	case "tool_call":
		b.flush()
		args, _ := json.Marshal(ev["args"])
		b.add("tool_call", string(args), str("tool"), str("call_id"))
	case "tool_result":
		b.flush()
		r := str("result")
		if len(r) > maxResultChars {
			r = r[:maxResultChars*2/3] + fmt.Sprintf("\n[… %d characters cut in the fixture …]\n", len(r)-maxResultChars) + r[len(r)-maxResultChars/3:]
			b.cutRes++
		}
		b.add("tool_result", r, str("tool"), str("call_id"))
	case "plan":
		b.f.Plan = nil
		rows, _ := ev["rows"].([]any)
		for _, r := range rows {
			m, _ := r.(map[string]any)
			s := func(k string) string { v, _ := m[k].(string); return v }
			b.f.Plan = append(b.f.Plan, PlanRow{Title: s("title"), Status: s("status"), DoneWhen: s("done_when")})
		}
	case "notification":
		b.notes++
	case "recap":
		b.flush()
		b.recap(str("detail"), str("note"))
	case "compaction":
		b.flush()
		sub, _ := ev["subsumed"].(float64)
		b.fold(int(sub), str("text"))
	}
}

// recap replaces everything since the latest user message (but the pending
// recap call) with the model's summary and the citation.
func (b *rebuild) recap(detail, note string) {
	b.recaps++
	_, text, ok := strings.Cut(detail, "Replaced with:\n")
	if !ok {
		text = detail
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(l, "  │ "), "  │"))
	}
	text = strings.TrimSpace(strings.Join(lines, "\n"))
	last := -1
	for i, e := range b.f.Entries {
		if e.Kind == "user" {
			last = i
		}
	}
	es := b.f.Entries
	var pending []Entry
	if n := len(es); n > 0 && es[n-1].Kind == "tool_call" && es[n-1].ToolName == "recap" {
		pending = append(pending, es[n-1])
		es = es[:n-1]
	}
	b.f.Entries = es[:last+1]
	b.add("assistant", text, "", "")
	b.add("recap", note, "", "")
	b.f.Entries = append(b.f.Entries, pending...)
}

var summarySizeRe = regexp.MustCompile(`summary \(([\d.]+)(k?)\)`)

// fold replays an earlier fold: the oldest sub entries but the first user
// message become one marker of the logged summary's size.
func (b *rebuild) fold(sub int, text string) {
	b.folds++
	tokens := 2000
	if m := summarySizeRe.FindStringSubmatch(text); m != nil {
		v, _ := strconv.ParseFloat(m[1], 64)
		if m[2] == "k" {
			v *= 1000
		}
		tokens = int(v)
	}
	var kept, gone []Entry
	pinned := false
	insertAt := -1
	for _, e := range b.f.Entries {
		switch {
		case !pinned && e.Kind == "user":
			pinned = true
			kept = append(kept, e)
		case len(gone) < sub && e.Kind != "compaction":
			gone = append(gone, e)
			if insertAt < 0 {
				insertAt = len(kept)
			}
		case e.Kind == "compaction" && len(gone) < sub:
			// An earlier marker is folded into the new one.
		default:
			kept = append(kept, e)
		}
	}
	if insertAt < 0 {
		insertAt = len(kept)
	}
	filler := "(The source run's fold summary was not logged: this marker stands in for it at its size, " +
		strconv.Itoa(tokens) + " tokens.)\n"
	body := filler
	want := int(float64(tokens) * b.f.CharsPerToken)
	for len(body) < want {
		body += "- earlier work, summarized; detail not available in this fixture.\n"
	}
	b.n++
	marker := Entry{ID: fmt.Sprintf("e%d", b.n), Kind: "compaction", Content: body, CreatedAt: b.n}
	b.f.Entries = append(kept[:insertAt:insertAt], append([]Entry{marker}, kept[insertAt:]...)...)
}

// outcome reads on past the cut to say how the fold ended in the source run.
func (b *rebuild) outcome(sc *bufio.Scanner, cut int) string {
	for sc.Scan() {
		var ev map[string]any
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev["type"] {
		case "compaction":
			s, _ := ev["text"].(string)
			return fmt.Sprintf("fold %d in the source run: %s", cut, s)
		case "compacting":
			if e, _ := ev["error"].(string); e != "" {
				return fmt.Sprintf("fold %d in the source run FAILED: %s", cut, e)
			}
		}
	}
	return fmt.Sprintf("fold %d in the source run: no outcome logged", cut)
}

func (b *rebuild) note() {
	t := &b.f.Trimmed
	if b.folds > 0 {
		*t = append(*t, fmt.Sprintf("%d earlier fold(s): summary text not logged; stand-in markers of the logged size", b.folds))
	}
	if b.recaps > 0 {
		*t = append(*t, fmt.Sprintf("%d recap(s): rebuilt from the recap event's summary, without stub lines; spans approximate", b.recaps))
	}
	if b.notes > 0 {
		*t = append(*t, fmt.Sprintf("%d notification(s) and any asides/repair prompts: not history entries in the log; dropped", b.notes))
	}
	if b.cutRes > 0 {
		*t = append(*t, fmt.Sprintf("%d tool result(s) over %d chars: cut to head and tail", b.cutRes, maxResultChars))
	}
	*t = append(*t, "reasoning dropped (not part of the history a fold reads); ids and times made up in log order")
}

var (
	windowRe   = regexp.MustCompile(`context window (\d+) tokens .*reserving (\d+) for the response`)
	measuredRe = regexp.MustCompile(`measured at ([\d.]+) chars/token`)
	overheadRe = regexp.MustCompile(`\+ (\d+) tokens per request`)
)

// cutTime is the time of the log's cut-th fold start.
func cutTime(path string, cut int) (time.Time, error) {
	fh, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	n := 0
	for sc.Scan() {
		l := sc.Bytes()
		if !strings.Contains(string(l[:min(len(l), 200)]), "compacting") {
			continue
		}
		var ev struct{ Type, Phase, TS string }
		if json.Unmarshal(l, &ev) != nil || ev.Type != "compacting" || ev.Phase != "start" {
			continue
		}
		if n++; n == cut {
			return time.Parse(time.RFC3339Nano, ev.TS)
		}
	}
	return time.Time{}, fmt.Errorf("%s: %d folds, no fold %d", path, n, cut)
}

// readStderr reads the numbers in force at cutAt from dun's stderr.
func readStderr(f *Fixture, path string, cutAt time.Time) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		l := sc.Text()
		if len(l) > 19 && !cutAt.IsZero() {
			if t, err := time.Parse("2006/01/02 15:04:05", l[:19]); err == nil && t.After(cutAt) {
				break
			}
		}
		if m := windowRe.FindStringSubmatch(l); m != nil {
			f.Window, _ = strconv.Atoi(m[1])
			f.Reserve, _ = strconv.Atoi(m[2])
		}
		if m := measuredRe.FindStringSubmatch(l); m != nil {
			f.CharsPerToken, _ = strconv.ParseFloat(m[1], 64)
		}
		if m := overheadRe.FindStringSubmatch(l); m != nil {
			f.Overhead, _ = strconv.Atoi(m[1])
		}
	}
	return sc.Err()
}
