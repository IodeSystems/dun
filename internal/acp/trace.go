package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dunhome"
)

// traceEnv turns the ACP trace on (DUN_ACP_TRACE=1 in the bridge's env).
const traceEnv = "DUN_ACP_TRACE"

// tracer writes one line per JSON-RPC message of the editor's stdio:
// time, pid, direction, method, id, session id. Never params, results or
// text. A nil *tracer does nothing, so the trace costs nothing when off.
type tracer struct {
	mu sync.Mutex
	w  io.Writer
	// pid is in each line: bridges share one file.
	pid int
}

// TracePath is the file the trace appends to.
func TracePath() string {
	return filepath.Join(dunhome.Dir(), "logs", "acp-trace.log")
}

// openTrace returns the tracer when DUN_ACP_TRACE=1, else nil. It prints
// the file's path once to errw.
func openTrace(errw io.Writer) *tracer {
	if os.Getenv(traceEnv) != "1" {
		return nil
	}
	p := TracePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		fmt.Fprintln(errw, "dun acp: trace off:", err)
		return nil
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(errw, "dun acp: trace off:", err)
		return nil
	}
	fmt.Fprintln(errw, "dun acp: tracing to", p)
	return &tracer{w: f, pid: os.Getpid()}
}

// note logs one line of the bridge's own: what it did with a message.
func (t *tracer) note(session, what string) {
	if t == nil {
		return
	}
	t.line("--", "bridge", "", session, what)
}

func (t *tracer) line(dir, method, id, session, extra string) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s pid=%d %s %s", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), t.pid, dir, method)
	if id != "" {
		fmt.Fprintf(&b, " id=%s", id)
	}
	if session != "" {
		fmt.Fprintf(&b, " session=%s", session)
	}
	if extra != "" {
		fmt.Fprintf(&b, " %s", extra)
	}
	b.WriteByte('\n')
	t.mu.Lock()
	t.w.Write(b.Bytes())
	t.mu.Unlock()
}

// message logs one JSON-RPC message (a line of the stream).
func (t *tracer) message(dir string, raw []byte) {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
		} `json:"params"`
		Result struct {
			SessionID string `json:"sessionId"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &m); err != nil {
		t.line(dir, "unparsed", "", "", fmt.Sprintf("bytes=%d", len(raw)))
		return
	}
	method := m.Method
	if method == "" {
		method = "result"
		if len(m.Error) > 0 && string(m.Error) != "null" {
			method = "error"
		}
	}
	sid := m.Params.SessionID
	if sid == "" {
		sid = m.Result.SessionID
	}
	t.line(dir, method, string(m.ID), sid, "")
}

// lineWriter splits a byte stream into lines for message.
type lineWriter struct {
	t   *tracer
	dir string
	buf []byte
}

func (l *lineWriter) feed(p []byte) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return
		}
		if i > 0 {
			l.t.message(l.dir, l.buf[:i])
		}
		l.buf = l.buf[i+1:]
	}
}

type traceReader struct {
	r io.Reader
	l lineWriter
}

func (t *traceReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		t.l.feed(p[:n])
	}
	return n, err
}

type traceWriter struct {
	mu sync.Mutex
	w  io.Writer
	l  lineWriter
}

func (t *traceWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	t.mu.Lock()
	t.l.feed(p[:n])
	t.mu.Unlock()
	return n, err
}

// wrapTrace returns in and out as they are when t is nil, else copies
// that trace each message.
func wrapTrace(t *tracer, in io.Reader, out io.Writer) (io.Reader, io.Writer) {
	if t == nil {
		return in, out
	}
	return &traceReader{r: in, l: lineWriter{t: t, dir: "in"}},
		&traceWriter{w: out, l: lineWriter{t: t, dir: "out"}}
}
