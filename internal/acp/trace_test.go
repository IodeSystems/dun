package acp

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestTraceRecordsMethodAndOmitsParams(t *testing.T) {
	var log bytes.Buffer
	tr := &tracer{w: &log, pid: 7}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"s1","prompt":[{"type":"text","text":"SECRET-PROMPT"}]}}` + "\n" +
		`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}` + "\n")
	var out bytes.Buffer
	r, w := wrapTrace(tr, in, &out)
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}
	// An answer written in two pieces is one line.
	w.Write([]byte(`{"jsonrpc":"2.0","id":3,"res`))
	w.Write([]byte(`ult":{"stopReason":"SECRET-RESULT"}}` + "\n"))
	w.Write([]byte(`{"jsonrpc":"2.0","id":4,"error":{"code":-1,"message":"SECRET-ERR"}}` + "\n"))
	got := log.String()
	for _, want := range []string{" in session/prompt id=3 session=s1", " in session/cancel session=s1", " out result id=3", " out error id=4", "pid=7"} {
		if !strings.Contains(got, want) {
			t.Errorf("trace lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"SECRET", "prompt\":", "text"} {
		if strings.Contains(got, bad) {
			t.Errorf("trace holds %q:\n%s", bad, got)
		}
	}
	if out.Len() == 0 {
		t.Error("writer did not pass bytes through")
	}
}

func TestTraceOffIsPassThrough(t *testing.T) {
	in := strings.NewReader("x")
	var out bytes.Buffer
	r, w := wrapTrace(nil, in, &out)
	if r != io.Reader(in) || w != io.Writer(&out) {
		t.Error("nil tracer wrapped the streams")
	}
	var nilT *tracer
	nilT.note("s", "queued") // must not panic
}
