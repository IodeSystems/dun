package acpgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
)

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
	m, _ := parseMsg([]byte(`{"a":2,"b":1}`))
	b, _ := json.Marshal(struct{ M msg }{m})
	if string(b) != `{"M":{"a":2,"b":1}}` {
		t.Fatalf("a msg inside JSON is its bytes: %s", b)
	}
	var back struct{ M msg }
	if err := json.Unmarshal(b, &back); err != nil || string(back.M.f["a"]) != "2" {
		t.Fatalf("a msg read from JSON has its fields: %v %v", back.M.f, err)
	}
}
