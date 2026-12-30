package acpgw

import (
	"bytes"
	"encoding/json"
	"errors"
)

// msg is one JSON-RPC 2.0 message, kept as its raw fields so a field the
// gateway does not know passes through unchanged. raw is the JSON
// parseMsg read it from, compacted: bytes() returns it instead of
// encoding f again. A change to a message is a copy (withID, setIn, a
// make and a loop): the copy has no raw until encoded() gives it one.
// Never write to the f of a message with raw: raw would not change.
type msg struct {
	f   fields
	raw []byte
}

// fields is a message's top-level fields, each its raw JSON.
type fields = map[string]json.RawMessage

// parseMsg reads one message from b. The message keeps b (raw): the
// caller does not reuse b's memory.
func parseMsg(b []byte) (msg, error) {
	var f fields
	if err := json.Unmarshal(b, &f); err != nil {
		return msg{}, err
	}
	if f == nil {
		return msg{}, errors.New("not a JSON-RPC object")
	}
	return msg{f: f, raw: compactLine(b)}, nil
}

// compactLine is b without insignificant whitespace (a line's newline, a
// pretty-printer's spaces), as encoding writes it: b itself when it has
// none, else a compacted copy. A log line has no newline inside.
func compactLine(b []byte) []byte {
	b = bytes.TrimRight(b, " \t\r\n")
	if isCompact(b) {
		return b
	}
	var c bytes.Buffer
	if json.Compact(&c, b) != nil {
		return nil
	}
	return c.Bytes()
}

// isCompact reports whether valid JSON b has no whitespace outside its
// strings.
func isCompact(b []byte) bool {
	in, esc := false, false
	for _, c := range b {
		switch {
		case esc:
			esc = false
		case in && c == '\\':
			esc = true
		case c == '"':
			in = !in
		case !in && (c == ' ' || c == '\t' || c == '\r' || c == '\n'):
			return false
		}
	}
	return true
}

func (m msg) method() string {
	var s string
	_ = json.Unmarshal(m.f["method"], &s)
	return s
}

func (m msg) hasID() bool {
	id, ok := m.f["id"]
	return ok && string(id) != "null"
}

func (m msg) isRequest() bool      { return m.method() != "" && m.hasID() }
func (m msg) isNotification() bool { return m.method() != "" && !m.hasID() }
func (m msg) isResponse() bool     { return m.method() == "" && m.hasID() }

// sessionID is params.sessionId, or result.sessionId for a response.
func (m msg) sessionID() string {
	for _, k := range []string{"params", "result"} {
		var v struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(m.f[k], &v) == nil && v.SessionID != "" {
			return v.SessionID
		}
	}
	return ""
}

// withID is a copy of m with id replaced.
func (m msg) withID(id json.RawMessage) msg {
	c := msg{f: make(fields, len(m.f))}
	for k, v := range m.f {
		c.f[k] = v
	}
	c.f["id"] = id
	return c
}

// withSessionID is a copy of m with params.sessionId, or else
// result.sessionId, set to sid; m itself when it has neither.
func (m msg) withSessionID(sid string) msg {
	for _, k := range []string{"params", "result"} {
		var p map[string]json.RawMessage
		if json.Unmarshal(m.f[k], &p) != nil || p == nil {
			continue
		}
		if _, ok := p["sessionId"]; !ok {
			continue
		}
		return setIn(m, k, p, "sessionId", sid)
	}
	return m
}

// setParam is a copy of m with params[key] set to v.
func setParam(m msg, key string, v any) msg {
	var p map[string]json.RawMessage
	if json.Unmarshal(m.f["params"], &p) != nil || p == nil {
		p = map[string]json.RawMessage{}
	}
	return setIn(m, "params", p, key, v)
}

func setIn(m msg, field string, p map[string]json.RawMessage, key string, v any) msg {
	p[key], _ = json.Marshal(v)
	c := msg{f: make(fields, len(m.f))}
	for k, v := range m.f {
		c.f[k] = v
	}
	c.f[field], _ = json.Marshal(p)
	return c
}

// bytes is m's JSON: the bytes it was parsed from, else its fields
// encoded.
func (m msg) bytes() []byte {
	if m.raw != nil {
		if rawCheck != nil {
			b, _ := json.Marshal(m.f)
			rawCheck(m.raw, b)
		}
		return m.raw
	}
	b, _ := json.Marshal(m.f)
	return b
}

// encoded is m with raw set: a changed copy encoded once, for the log,
// the window and each desk it goes to.
func (m msg) encoded() msg {
	if m.raw == nil {
		m.raw, _ = json.Marshal(m.f)
	}
	return m
}

// rawCheck, when set (the package's tests, rawdiff_test.go), is given each
// raw a message's bytes() returns and its fields encoded, which bytes()
// returned before raw.
var rawCheck func(raw, encoded []byte)

func (m msg) MarshalJSON() ([]byte, error) { return m.bytes(), nil }

func (m *msg) UnmarshalJSON(b []byte) error {
	var f fields
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*m = msg{f: f}
	return nil
}

func rawString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func notification(method string, params any) msg {
	p, _ := json.Marshal(params)
	return msg{f: fields{"jsonrpc": rawString("2.0"), "method": rawString(method), "params": p}}
}

func response(id json.RawMessage, result any) msg {
	r, _ := json.Marshal(result)
	return msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "result": r}}
}

func errorResponse(id json.RawMessage, code int, message string) msg {
	e, _ := json.Marshal(map[string]any{"code": code, "message": message})
	return msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "error": e}}
}

// JSON-RPC error codes the gateway sends.
const (
	codeInternal       = -32603
	codeInvalidRequest = -32600
	codeInvalidParams  = -32602
)
