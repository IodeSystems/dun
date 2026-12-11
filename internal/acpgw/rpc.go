package acpgw

import (
	"encoding/json"
	"errors"
)

// msg is one JSON-RPC 2.0 message, kept as its raw fields so a field the
// gateway does not know passes through unchanged.
type msg map[string]json.RawMessage

func parseMsg(b []byte) (msg, error) {
	var m msg
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("not a JSON-RPC object")
	}
	return m, nil
}

func (m msg) method() string {
	var s string
	_ = json.Unmarshal(m["method"], &s)
	return s
}

func (m msg) hasID() bool {
	id, ok := m["id"]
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
		if json.Unmarshal(m[k], &v) == nil && v.SessionID != "" {
			return v.SessionID
		}
	}
	return ""
}

// withID is a copy of m with id replaced.
func (m msg) withID(id json.RawMessage) msg {
	c := make(msg, len(m))
	for k, v := range m {
		c[k] = v
	}
	c["id"] = id
	return c
}

func (m msg) bytes() []byte {
	b, _ := json.Marshal(m)
	return b
}

func rawString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func notification(method string, params any) msg {
	p, _ := json.Marshal(params)
	return msg{"jsonrpc": rawString("2.0"), "method": rawString(method), "params": p}
}

func response(id json.RawMessage, result any) msg {
	r, _ := json.Marshal(result)
	return msg{"jsonrpc": rawString("2.0"), "id": id, "result": r}
}

func errorResponse(id json.RawMessage, code int, message string) msg {
	e, _ := json.Marshal(map[string]any{"code": code, "message": message})
	return msg{"jsonrpc": rawString("2.0"), "id": id, "error": e}
}

// JSON-RPC error codes the gateway sends.
const (
	codeInternal       = -32603
	codeInvalidRequest = -32600
	codeInvalidParams  = -32602
)
