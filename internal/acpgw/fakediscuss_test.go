package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// fakeDiscussEnv makes the fake agent a dun that discusses (_dun/discuss,
// reviewdiscuss.go): the folder it writes what it got to. It advertises
// dun/discuss, answers /file mode and /file add as dun does (each reply
// after its prompt's answer), keeps each session/new's params
// (new-<sid>.json) and each _dun/discuss's (discuss.log, a line each),
// and holds one discussion per review: a
// start makes sub-agent 1 of it, a lookup finds it, an end drops it.
const fakeDiscussEnv = "ACPGW_FAKE_DISCUSS"

type fakeDiscussion struct {
	send   func(map[string]any)
	update func(sid, text string)
	held   map[string]int // review id → its sub-agent
}

func newFakeDiscussion(send func(map[string]any), update func(sid, text string)) *fakeDiscussion {
	return &fakeDiscussion{send: send, update: update, held: map[string]int{}}
}

func fakeDiscussDir() string { return os.Getenv(fakeDiscussEnv) }

// caps adds dun/discuss to meta when it is on.
func (f *fakeDiscussion) caps(meta map[string]any) map[string]any {
	if fakeDiscussDir() != "" {
		meta["dun/discuss"] = map[string]any{"method": "_dun/discuss"}
	}
	return meta
}

// opened keeps a session/new's params, a line each in new.log (each
// session its own process: their ids repeat).
func (f *fakeDiscussion) opened(params json.RawMessage) {
	if d := fakeDiscussDir(); d != "" {
		if fh, err := os.OpenFile(filepath.Join(d, "new.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = fh.Write(append(append([]byte(nil), params...), '\n'))
			_ = fh.Close()
		}
	}
}

// prompt answers dun's /file lines; false for any other prompt.
func (f *fakeDiscussion) prompt(id json.RawMessage, sid, text string) bool {
	if fakeDiscussDir() == "" || !strings.HasPrefix(text, "/file ") {
		return false
	}
	reply := "files: added"
	if strings.HasPrefix(text, "/file mode") {
		reply = "files: the workspace . is read only (decided at session scope)"
	}
	// The reply after the prompt's answer, as dun's bridge sends one that
	// came after slashWait: the gateway reads it all the same.
	f.send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
	f.update(sid, reply)
	return true
}

// discuss answers _dun/discuss.
func (f *fakeDiscussion) discuss(id, params json.RawMessage) {
	d := fakeDiscussDir()
	if d == "" {
		f.send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "no _dun/discuss"}})
		return
	}
	if fh, err := os.OpenFile(filepath.Join(d, "discuss.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = fh.Write(append(append([]byte(nil), params...), '\n'))
		_ = fh.Close()
	}
	var p struct {
		Review string `json:"review"`
		Item   string `json:"item"`
		Start  bool   `json:"start"`
		End    bool   `json:"end"`
	}
	_ = json.Unmarshal(params, &p)
	switch {
	case p.End:
		delete(f.held, p.Review)
		f.send(map[string]any{"id": id, "result": map[string]any{}})
	case f.held[p.Review] > 0:
		f.send(map[string]any{"id": id, "result": map[string]any{"agent": f.held[p.Review]}})
	case p.Start && p.Item != "":
		f.held[p.Review] = 1
		f.send(map[string]any{"id": id, "result": map[string]any{"agent": 1, "started": true}})
	case p.Start:
		f.send(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "the review's items are required"}})
	default:
		f.send(map[string]any{"id": id, "result": map[string]any{"agent": 0, "started": false}})
	}
}

// capsOf is caps with dun/discuss in its _meta when it is on.
func (f *fakeDiscussion) capsOf(caps map[string]any) map[string]any {
	if meta, ok := caps["_meta"].(map[string]any); ok {
		f.caps(meta)
	}
	return caps
}
