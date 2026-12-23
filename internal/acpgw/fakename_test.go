package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// fakeNamesEnv makes the fake agent a dun that names its sessions
// (_dun/session/name, names.go): the folder it writes each request to
// (name.log, a line each). "hold:<dir>" holds the answer until the next
// answer to its question (the fake's "ask" prompt) has ended that turn: a
// name asked for while the person's turn runs.
const fakeNamesEnv = "ACPGW_FAKE_NAMES"

// fakeTitle is the name the fake gives.
const fakeTitle = "Welcome note"

type fakeNamer struct {
	send    func(map[string]any)
	pending []json.RawMessage // held requests' ids
}

func fakeNameConf() (dir string, hold bool) {
	v := os.Getenv(fakeNamesEnv)
	if d, ok := strings.CutPrefix(v, "hold:"); ok {
		return d, true
	}
	return v, false
}

// capsOf adds dun/name to caps' _meta when it is on.
func (f *fakeNamer) capsOf(caps map[string]any) map[string]any {
	if d, _ := fakeNameConf(); d != "" {
		if meta, ok := caps["_meta"].(map[string]any); ok {
			meta["dun/name"] = map[string]any{"method": "_dun/session/name"}
		}
	}
	return caps
}

// name answers _dun/session/name, or holds it.
func (f *fakeNamer) name(id, params json.RawMessage) {
	d, hold := fakeNameConf()
	if d == "" {
		f.send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "no _dun/session/name"}})
		return
	}
	if fh, err := os.OpenFile(filepath.Join(d, "name.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = fh.Write(append(append([]byte(nil), params...), '\n'))
		_ = fh.Close()
	}
	if hold {
		f.pending = append(f.pending, id)
		return
	}
	f.send(map[string]any{"id": id, "result": map[string]any{"title": fakeTitle}})
}

// release answers the held requests.
func (f *fakeNamer) release() {
	for _, id := range f.pending {
		f.send(map[string]any{"id": id, "result": map[string]any{"title": fakeTitle}})
	}
	f.pending = nil
}
