package hostlink

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/iodesystems/dun/internal/tunnel"
)

// The split key's ceremonies (agentkit's trust/keypart, mounted by
// internal/trustkp): a device's POST /_sys/keypart/<route> carries
//
//	{"method": "GET"|"POST" (default POST), "origin": the page's origin,
//	 "in": keypart's request body}
//
// and is answered with keypart's status and JSON. The device is the
// tunnel's key, as for every system call; the origin is the desk's word
// (a tunnel stream has no Origin a browser set), which keypart checks
// against the tap's own (trustkp.Service.Person). Neither the body nor
// the answer is recorded: a split carries part 1, an unlock a wrap.

const keypartPrefix = "/_sys/keypart/"

// Keypart serves keypart's route (relative: /begin, /draft/begin, …) for
// the device whose tunnel key is peer.
type Keypart interface {
	Serve(ctx context.Context, peer []byte, origin, method, route string, body []byte) (int, any)
}

func (l *Link) serveKeypart(st *tunnel.Stream, peer, body []byte) {
	route := "/" + strings.TrimPrefix(st.Open.Path, keypartPrefix)
	l.record("sys in "+st.Open.Path, nil)
	if st.Open.Method != http.MethodPost {
		answer(st, http.StatusMethodNotAllowed, map[string]string{"error": "POST the call's envelope: {method, origin, in}"})
		return
	}
	var env struct {
		Method string          `json:"method"`
		Origin string          `json:"origin"`
		In     json.RawMessage `json:"in"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		answer(st, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if env.Method == "" {
		env.Method = http.MethodPost
	}
	if env.Method == http.MethodPost && len(env.In) == 0 {
		env.In = json.RawMessage("{}")
	}
	status, out := l.Keypart.Serve(context.Background(), peer, env.Origin, env.Method, route, env.In)
	answer(st, status, out)
}
