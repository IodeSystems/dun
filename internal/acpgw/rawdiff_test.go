package acpgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func uintptrOf(p *byte) uintptr { return uintptr(unsafe.Pointer(p)) }

// rawDiff compares, across every test of the package, the bytes a parsed
// message's bytes() returns (its raw, written to the log and the desks)
// with its fields encoded (what bytes() returned before raw). The fake
// agent and the test desks encode with encoding/json, as the gateway did:
// a difference is a change to the log's bytes.
var rawDiff = &rawDiffs{}

type rawDiffs struct {
	mu    sync.Mutex
	n     int
	diffs []string
}

func (d *rawDiffs) check(raw, encoded []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n++
	if !bytes.Equal(raw, encoded) && len(d.diffs) < 5 {
		d.diffs = append(d.diffs, fmt.Sprintf("raw:     %.300s\nencoded: %.300s", raw, encoded))
	}
}

func (d *rawDiffs) failed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.diffs) == 0 {
		return false
	}
	fmt.Fprintf(os.Stderr, "FAIL: rawdiff: of %d messages, these bytes() differ from their fields encoded:\n", d.n)
	for _, s := range d.diffs {
		fmt.Fprintln(os.Stderr, s)
	}
	return true
}

func TestParseMsgKeepsItsBytes(t *testing.T) {
	t.Parallel()
	line := []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1"}}` + "\n")
	m, err := parseMsg(line)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.bytes(); &got[0] != &line[0] || len(got) != len(line)-1 {
		t.Fatalf("bytes() is not the line it was parsed from, its newline cut: %s", got)
	}
	if got := m.withSessionID("d1").bytes(); !bytes.Contains(got, []byte(`"sessionId":"d1"`)) {
		t.Fatalf("a changed copy encodes its change: %s", got)
	}
	if got := string(m.bytes()); got != string(line[:len(line)-1]) {
		t.Fatalf("the copy changed the original: %s", got)
	}
}

func TestParseMsgCompacts(t *testing.T) {
	t.Parallel()
	m, err := parseMsg([]byte("{\n  \"jsonrpc\": \"2.0\",\n  \"method\": \"x\",\n  \"params\": {\"text\": \"a b\\n\\\" c\"}\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"jsonrpc":"2.0","method":"x","params":{"text":"a b\n\" c"}}`
	if got := string(m.bytes()); got != want {
		t.Fatalf("bytes() = %s, want %s", got, want)
	}
}

func TestMsgInJSON(t *testing.T) {
	t.Parallel()
	m, _ := parseMsg([]byte(`{"a":2,"b":1}`))
	b, _ := json.Marshal(struct{ M msg }{m})
	if string(b) != `{"M":{"a":2,"b":1}}` {
		t.Fatalf("a msg inside JSON is its bytes: %s", b)
	}
	var back struct{ M msg }
	if err := json.Unmarshal(b, &back); err != nil || string(back.M.get("a")) != "2" {
		t.Fatalf("a msg read from JSON has its fields: %v %v", back.M.fieldMap(), err)
	}
}

// splitObject's fields are json.Unmarshal's, each a subslice of the line
// (a message with an escaped key is kept as a map instead).
func TestSplitObjectMatchesUnmarshal(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`{}`,
		`{"a":1}`,
		`{"jsonrpc":"2.0","id":7,"method":"session/update","params":{"sessionId":"s","update":{"text":"a},{\"b\":[1,2]","n":null}}}`,
		`{"k\"ey":"v","k\u00e9":true,"a\\b":[{"x":"]"},[]],"e":""}`,
		`{"a":1,"a":2}`,
		` { "a" : [ 1 , { "b" : "c d" } ] , "z" : -1.5e3 }` + "\n",
		`{"s":"<&>\u2028","u":"日本"}`,
	} {
		m, err := parseMsg([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		var want map[string]json.RawMessage
		if err := json.Unmarshal([]byte(in), &want); err != nil {
			t.Fatal(err)
		}
		if len(m.fieldMap()) != len(want) {
			t.Fatalf("%s: %d fields, want %d", in, len(m.fieldMap()), len(want))
		}
		for k, v := range want {
			var c bytes.Buffer
			_ = json.Compact(&c, v)
			if got, ok := m.lookup(k); !ok || !bytes.Equal(got, c.Bytes()) {
				t.Fatalf("%s: field %q = %s, want %s", in, k, got, c.Bytes())
			}
			if got := m.get(k); m.at != nil && !inside(got, m.raw) {
				t.Fatalf("%s: field %q is a copy, not a subslice of raw", in, k)
			}
		}
	}
	if m, _ := parseMsg([]byte(`{"k\"ey":1}`)); m.at != nil || string(m.get(`k"ey`)) != "1" {
		t.Fatalf("an escaped key: %+v", m)
	}
	for _, in := range []string{`null`, `[1]`, `"x"`, `3`, `{"a":`, `{"a" 1}`, ``} {
		if _, err := parseMsg([]byte(in)); err == nil {
			t.Fatalf("%q parsed as a message", in)
		}
	}
}

// inside reports whether s's bytes are within b's.
func inside(s, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	lo, hi := &b[0], &b[len(b)-1]
	return uintptrOf(&s[0]) >= uintptrOf(lo) && uintptrOf(&s[len(s)-1]) <= uintptrOf(hi)
}

// objectField finds a field as a decode does: the last of a repeated
// key, none in a non-object, an escaped key's by decoding; a built
// message's field with whitespace is decoded.
func TestObjectField(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		b, k, want string
		compact    bool
	}{
		{`{"a":1,"b":{"c":"x,}"},"d":[1,{"e":2}]}`, "b", `{"c":"x,}"}`, true},
		{`{"a":1,"b":2,"a":3}`, "a", `3`, true},
		{`{"a\u0062":1}`, "ab", `1`, true},
		{`{ "a" : 1 }`, "a", `1`, false},
		{`{"a":`, "a", ``, false},
		{`[1]`, "a", ``, true},
		{`{}`, "a", ``, true},
	} {
		if got := string(objectField(json.RawMessage(c.b), c.k, c.compact)); got != c.want {
			t.Errorf("objectField(%s, %q) = %q, want %q", c.b, c.k, got, c.want)
		}
	}
	m, err := parseMsg([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"content":{"text":"\"sessionUpdate\":\"plan\""},"sessionUpdate":"agent_message_chunk"}}}`))
	if err != nil || m.updateKind() != "agent_message_chunk" {
		t.Fatalf("updateKind = %q (%v)", m.updateKind(), err)
	}
}

// The read's background fold ends where applying every message ends:
// open calls with their titles, the last jobs list, a turn's end.
func TestBgFoldMatchesApply(t *testing.T) {
	t.Parallel()
	up := func(u map[string]any) msg {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s", "update": u}})
		m, err := parseMsg(b)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	jobs := func(n int) msg {
		rows := []any{}
		for i := 0; i < n; i++ {
			rows = append(rows, map[string]any{"id": fmt.Sprint(i)})
		}
		return up(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"dun": map[string]any{"jobs": rows}}})
	}
	done, _ := parseMsg([]byte(`{"jsonrpc":"2.0","method":"` + notePromptDone + `","params":{"sessionId":"s"}}`))
	logs := [][]msg{
		{up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "a", "title": "A", "status": "in_progress"}),
			up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "a", "title": "A2"}),
			up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "b", "title": "B", "status": "in_progress"}),
			up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "b", "status": "completed"}),
			jobs(2), up(map[string]any{"sessionUpdate": "session_info_update", "title": "jobs"}),
			up(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"dun": map[string]any{"jobs": nil}}}),
			up(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": `"sessionUpdate":"tool_call"`}})},
		{up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "a", "status": "in_progress"}), done, jobs(1),
			up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "z", "status": "completed"})},
	}
	now := time.Now()
	for i, l := range logs {
		var want bgTrack
		var f bgFold
		for _, m := range l {
			want.apply(m, now)
			f.add(m)
		}
		got := f.clone().track(now)
		if g, w := bgString(got), bgString(want); g != w {
			t.Errorf("log %d: fold %s, apply %s", i, g, w)
		}
	}
}

func bgString(t bgTrack) string {
	var calls []string
	for _, c := range t.calls {
		calls = append(calls, fmt.Sprintf("%+v", *c))
	}
	sort.Strings(calls)
	return fmt.Sprint(calls, t.jobs)
}
