package acpgw

import (
	"bytes"
	"encoding/json"
	"errors"
)

// msg is one JSON-RPC 2.0 message, kept as its raw fields so a field the
// gateway does not know passes through unchanged. Two forms:
//
//   - Parsed (parseMsg): raw is the JSON read, compacted, and at is where
//     each top-level field is in it. A field (get) is a subslice of raw:
//     nothing is copied and no map is made, so a log window of parsed
//     messages costs its bytes and a few words each.
//   - Built (a literal, notification, clone and the helpers on it): f is
//     the fields. encoded() gives it raw, once, for the log and the desks.
//
// A change to a message is a copy (clone, withID, setIn) that is built.
// Write only to a built message's f, before encoded(): raw would not
// change.
type msg struct {
	f   fields
	raw []byte
	at  []span
}

// fields is a message's top-level fields, each its raw JSON.
type fields = map[string]json.RawMessage

// span is one top-level field of a parsed message: raw[k0:k1] its key
// (no quotes, no escapes), raw[v0:v1] its value.
type span struct{ k0, k1, v0, v1 uint32 }

var errNotObject = errors.New("not a JSON-RPC object")

// parseMsg reads one message from b. The message keeps b (raw, and its
// fields point into it): the caller does not reuse b's memory.
func parseMsg(b []byte) (msg, error) {
	if !json.Valid(b) {
		var v any
		return msg{}, json.Unmarshal(b, &v) // the same error as before
	}
	raw := compactLine(b)
	at, plain, err := splitObject(raw)
	if err != nil {
		return msg{}, err
	}
	if !plain { // a key with an escape: rare, kept as a map
		var f fields
		_ = json.Unmarshal(raw, &f)
		return msg{f: f, raw: raw}, nil
	}
	return msg{raw: raw, at: at}, nil
}

// get is m's top-level field k, nil when it has none.
func (m msg) get(k string) json.RawMessage {
	v, _ := m.lookup(k)
	return v
}

// lookup is m's top-level field k and whether m has it. A key that
// repeats has its last value, as json.Unmarshal gives.
func (m msg) lookup(k string) (json.RawMessage, bool) {
	if m.at == nil {
		v, ok := m.f[k]
		return v, ok
	}
	for i := len(m.at) - 1; i >= 0; i-- {
		sp := m.at[i]
		if string(m.raw[sp.k0:sp.k1]) == k {
			return json.RawMessage(m.raw[sp.v0:sp.v1:sp.v1]), true
		}
	}
	return nil, false
}

// isNil reports whether m is no message (the zero msg).
func (m msg) isNil() bool { return m.f == nil && m.at == nil }

// fieldMap is m's fields as a map: f itself for a built message, a new map
// (its values still in raw) for a parsed one. Read it; never write to it.
func (m msg) fieldMap() fields {
	if m.at == nil {
		return m.f
	}
	f := make(fields, len(m.at))
	for _, sp := range m.at {
		f[string(m.raw[sp.k0:sp.k1])] = json.RawMessage(m.raw[sp.v0:sp.v1:sp.v1])
	}
	return f
}

// clone is a built copy of m, to change.
func (m msg) clone() msg {
	c := msg{f: make(fields, max(len(m.f), len(m.at))+1)}
	for k, v := range m.fieldMap() {
		c.f[k] = v
	}
	return c
}

// splitObject is where each top-level field of b, valid compact JSON, is;
// plain is false when a key has an escape (at is then incomplete).
func splitObject(b []byte) (at []span, plain bool, err error) {
	if len(b) < 2 || b[0] != '{' {
		return nil, false, errNotObject // null, an array, a string, a number
	}
	at = make([]span, 0, 4)
	i := 1
	if b[i] == '}' {
		return at, true, nil
	}
	plain = true
	for {
		ke := stringEnd(b, i)
		if bytes.IndexByte(b[i:ke], '\\') >= 0 {
			plain = false
		}
		vs := ke + 1 // past ':'
		ve := valueEnd(b, vs)
		at = append(at, span{uint32(i + 1), uint32(ke - 1), uint32(vs), uint32(ve)})
		if b[ve] == '}' {
			return at, plain, nil
		}
		i = ve + 1 // past ','
	}
}

// stringEnd is the index just past the string that starts at b[i].
func stringEnd(b []byte, i int) int {
	for j := i + 1; ; j++ {
		switch b[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
}

// valueEnd is the index just past the value that starts at b[i], in
// valid compact JSON: the ',' or the '}' or ']' that closes its parent.
func valueEnd(b []byte, i int) int {
	depth := 0
	for j := i; ; j++ {
		switch b[j] {
		case '"':
			j = stringEnd(b, j) - 1
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return j
			}
			depth--
		case ',':
			if depth == 0 {
				return j
			}
		}
	}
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
	_ = json.Compact(&c, b) // b is valid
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
	_ = json.Unmarshal(m.get("method"), &s)
	return s
}

func (m msg) hasID() bool {
	id, ok := m.lookup("id")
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
		if json.Unmarshal(m.get(k), &v) == nil && v.SessionID != "" {
			return v.SessionID
		}
	}
	return ""
}

// withID is a copy of m with id replaced.
func (m msg) withID(id json.RawMessage) msg {
	c := m.clone()
	c.f["id"] = id
	return c
}

// withSessionID is a copy of m with params.sessionId, or else
// result.sessionId, set to sid; m itself when it has neither.
func (m msg) withSessionID(sid string) msg {
	for _, k := range []string{"params", "result"} {
		var p map[string]json.RawMessage
		if json.Unmarshal(m.get(k), &p) != nil || p == nil {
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
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		p = map[string]json.RawMessage{}
	}
	return setIn(m, "params", p, key, v)
}

func setIn(m msg, field string, p map[string]json.RawMessage, key string, v any) msg {
	p[key], _ = json.Marshal(v)
	c := m.clone()
	c.f[field], _ = json.Marshal(p)
	return c
}

// bytes is m's JSON: the bytes it was parsed from, else its fields
// encoded.
func (m msg) bytes() []byte {
	if m.raw != nil {
		if rawCheck != nil {
			b, _ := json.Marshal(m.fieldMap())
			rawCheck(m.raw, b)
		}
		return m.raw
	}
	b, _ := json.Marshal(m.fieldMap())
	return b
}

// encoded is m with raw set: a changed copy encoded once, for the log,
// the window and each desk it goes to.
func (m msg) encoded() msg {
	if m.raw == nil {
		m.raw, _ = json.Marshal(m.fieldMap())
	}
	return m
}

// rawCheck, when set (the package's tests, rawdiff_test.go), is given each
// raw a message's bytes() returns and its fields encoded, which bytes()
// returned before raw.
var rawCheck func(raw, encoded []byte)

func (m msg) MarshalJSON() ([]byte, error) { return m.bytes(), nil }

func (m *msg) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*m = msg{}
		return nil
	}
	p, err := parseMsg(bytes.Clone(b)) // b is the decoder's
	if err != nil {
		return err
	}
	*m = p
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
