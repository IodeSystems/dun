package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordRig is a gateway home with a fake dun whose record is a file
// (fakerecord_test.go), and a session with turns c1 and c2.
type recordRig struct {
	t              *testing.T
	home, cwd, sid string
	record         string
	env            map[string]string
	before         []string // the log file's lines after the turns
	firstSeqHeader string
}

func newRecordRig(t *testing.T) *recordRig {
	t.Helper()
	r := &recordRig{t: t, home: t.TempDir(), cwd: t.TempDir()}
	r.record = filepath.Join(t.TempDir(), "record")
	r.env = map[string]string{fakeLoadEnv: "1", fakeRecordEnv: r.record}
	g := newHomeServer(t, r.home, r.env)
	d := dial(t, g.hs)
	d.init()
	r.sid = d.newSessionIn(r.cwd)
	d.promptAll(r.sid, "rec c1")
	d.promptAll(r.sid, "rec c2")
	g.stop()
	r.before = logLines(t, r.home, r.sid)
	return r
}

// load restarts the gateway, loads the session, and returns the texts
// of the updates the desk was sent and the log file's lines after.
func (r *recordRig) load() (string, []string) {
	r.t.Helper()
	g := newHomeServer(r.t, r.home, r.env)
	d := dial(r.t, g.hs)
	d.init()
	res, seen := d.load(r.sid, r.cwd)
	if res.Error != nil {
		r.t.Fatalf("session/load: %s", res.Error)
	}
	var texts []string
	for _, x := range seen {
		if x.Method == "session/update" {
			texts = append(texts, chunkText(x))
		}
	}
	g.stop()
	return strings.Join(texts, "\n"), logLines(r.t, r.home, r.sid)
}

func (r *recordRig) addRecord(lines ...string) {
	r.t.Helper()
	f, err := os.OpenFile(r.record, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *recordRig) addLog(ms ...msg) {
	r.t.Helper()
	f, err := os.OpenFile(filepath.Join(r.home, "logs", "fake", logFileName(r.sid)), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	for _, m := range ms {
		if _, err := f.Write(append(m.bytes(), '\n')); err != nil {
			r.t.Fatal(err)
		}
	}
}

// count is how many lines of the log file carry text.
func count(lines []string, text string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, text) {
			n++
		}
	}
	return n
}

// A dun session's load (docs/dun-acp.md "The incremental load"): the
// agent replays only the record's entries after the log's newest record
// seq W; the log keeps its entries up to W's line, byte for byte, with
// their seqs, and the replay is appended. A turn made while the gateway
// was away (c3) comes in; each turn is in the log once.
func TestRecordSeq_LoadAppendsAfterW(t *testing.T) {
	r := newRecordRig(t)
	r.addRecord("c3")
	texts, after := r.load()
	for _, c := range []string{"c1", "c2", "c3"} {
		if n := strings.Count(texts, "agent_message_chunk:did "+c); n != 1 {
			t.Errorf("the desk got %q %d times:\n%s", "did "+c, n, texts)
		}
		if n := count(after, `"text":"did `+c+`"`); n != 1 {
			t.Errorf("the log has %q %d times:\n%s", "did "+c, n, strings.Join(after, "\n"))
		}
	}
	// Up to W's line (c2's seq, the last of the turns) the file is as it
	// was: the header and every entry, their seqs with them.
	w := 0
	for i, l := range r.before {
		if strings.Contains(l, recordSeqKey) {
			w = i
		}
	}
	for i := 0; i <= w; i++ {
		if after[i] != r.before[i] {
			t.Fatalf("line %d changed on the load:\n was %s\n now %s", i, r.before[i], after[i])
		}
	}
	if !strings.Contains(after[w+1], `"text":"rec c3"`) {
		t.Fatalf("the replay does not follow W's line: %s", after[w+1])
	}
}

// A gateway killed mid-message leaves the reply's first chunks after W:
// the load cuts them and the record's whole entry takes their place.
func TestRecordSeq_LoadReplacesThePartialTail(t *testing.T) {
	r := newRecordRig(t)
	r.addLog(chunkMsg("user_message_chunk", "rec c3"), chunkMsg("agent_message_chunk", "did c"))
	r.addRecord("c3")
	texts, after := r.load()
	if strings.Contains(texts, "agent_message_chunk:did c\n") || count(after, `"text":"did c"`) != 0 {
		t.Fatalf("the partial reply is still there:\n%s", texts)
	}
	if n := count(after, `"text":"rec c3"`); n != 1 {
		t.Fatalf("c3's message %d times in the log", n)
	}
	if n := count(after, `"text":"did c3"`); n != 1 {
		t.Fatalf("c3's reply %d times in the log", n)
	}
}

// A load the agent answers with the whole conversation (an older bridge
// or dund, a gap over the cap) takes today's path: the replay joined
// below what the saved log has before it.
func TestRecordSeq_LoadInFullWhenNotAnswered(t *testing.T) {
	r := newRecordRig(t)
	// A record that no longer has W (another record, or one the cap cut):
	// the fake replays all of it, and says no afterSeq.
	if err := os.WriteFile(r.record, []byte("c9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	texts, after := r.load()
	if !strings.Contains(texts, "agent_message_chunk:did c9") || count(after, `"text":"did c9"`) != 1 {
		t.Fatalf("the full replay is not the log:\n%s", texts)
	}
	if count(after, recordSeqKey) != 1 {
		t.Fatalf("the saved entries are kept above a replay they share nothing with:\n%s", strings.Join(after, "\n"))
	}
}

// A tombstone: an entry at or below W the session dropped since (the
// person's message the engine gave back) leaves the log and the window.
func TestRecordSeq_LoadTombstone(t *testing.T) {
	r := newRecordRig(t)
	r.addRecord("drop 1")
	texts, after := r.load()
	if strings.Contains(texts, "user_message_chunk:rec c1") || count(after, `"text":"rec c1"`) != 0 {
		t.Fatalf("the dropped message is still there:\n%s\nlog:\n%s", texts, strings.Join(after, "\n"))
	}
	if !strings.Contains(texts, "user_message_chunk:rec c2") || count(after, `"text":"rec c2"`) != 1 {
		t.Fatalf("the other message went too:\n%s\nlog:\n%s", texts, strings.Join(after, "\n"))
	}
	var hdr logHeader
	if json.Unmarshal([]byte(after[0]), &hdr) != nil || hdr.SessionID != r.sid {
		t.Fatalf("the rewritten log's header: %s", after[0])
	}
}

// Seqs flushed together (a turn's end) share the updates before them: a
// tombstone removes its own message, found by its text, not the
// neighbour's that sits between the same seq lines.
func TestRecordSeq_TombstoneLeavesTheNeighbour(t *testing.T) {
	user := func(text string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"content":{"text":"` + text + `","type":"text"},"sessionUpdate":"user_message_chunk"}}}`
	}
	image := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"content":{"type":"image","data":"AA==","mimeType":"image/png"},"sessionUpdate":"user_message_chunk"}}}`
	seq := func(n int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"_meta":{"dun/recordSeq":%d},"sessionUpdate":"session_info_update"}}}`, n)
	}
	s := &session{}
	for _, l := range []string{user("look at this"), image, user("and this"), seq(1), seq(2)} {
		m, err := parseMsg([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		s.remember(m)
	}
	if !s.withTombstones([]droppedEntry{{Seq: 1, Text: "look at this"}}, 2) {
		t.Fatal("nothing removed")
	}
	var got []string
	for _, m := range s.log {
		got = append(got, string(m.raw))
	}
	if want := []string{user("and this"), seq(2)}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("log after the tombstone:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Two messages of one text, their seqs together after both (a turn's
// end): dropping the first removes the first, not the one nearest its
// seq line. dund says how many of that text came after it (Later), and
// the gateway counts them back from W's line.
func TestRecordSeq_TombstoneOfTwoAlike(t *testing.T) {
	user := func(text string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"content":{"text":"` + text + `","type":"text"},"sessionUpdate":"user_message_chunk"}}}`
	}
	reply := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"content":{"text":"ok","type":"text"},"sessionUpdate":"agent_message_chunk"}}}`
	seq := func(n int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"_meta":{"dun/recordSeq":%d},"sessionUpdate":"session_info_update"}}}`, n)
	}
	s := &session{}
	for _, l := range []string{user("again"), reply, user("again"), seq(1), seq(2), seq(3)} {
		m, err := parseMsg([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		s.remember(m)
	}
	if !s.withTombstones([]droppedEntry{{Seq: 1, Text: "again", Later: 1}}, 3) {
		t.Fatal("nothing removed")
	}
	var got []string
	for _, m := range s.log {
		got = append(got, string(m.raw))
	}
	if want := []string{reply, user("again"), seq(2), seq(3)}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("log after the tombstone:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
