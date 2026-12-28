package hostshare

import (
	"net/http"
	"regexp"
	"testing"
)

// share.list and share.http on the wire, as literals captured from the
// build before dundpeer's typed registry (86dc6b0f): the frames each side
// of a share sees, ids and stream ids as N. A change to the types' names,
// bodies, replies, stream messages or the caps fails here.
// idN is an id or stream id written N, quoted.
var idN = regexp.MustCompile(`:N\b`)

func TestWireUnchangedForShares(t *testing.T) {
	w := newWorld(t, 0.4)
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, Models: []string{"small"}, CapUSD: 1})
	if st, body, _ := w.hz.do(t, http.MethodGet, "/share/state", ""); st != http.StatusOK {
		t.Fatalf("state: %d %s", st, body)
	}
	if st, body, _ := w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small","messages":[]}`); st != http.StatusOK {
		t.Fatalf("chat: %d %s", st, body)
	}
	const caps = `"caps":["fwd.open","peer.hello","peer.list","peer.ping","share.http","share.list","st.open"]`
	seen := func(n *node, frames ...string) {
		t.Helper()
		n.tmu.Lock()
		got := n.frames.String()
		n.tmu.Unlock()
		for _, f := range frames {
			re := regexp.MustCompile(idN.ReplaceAllString(regexp.QuoteMeta(f), `:\d+`))
			if !re.MatchString(got) {
				t.Errorf("%s did not see %s\nit saw: %s", n.name, f, got)
			}
		}
	}
	// What hz sent: desktop's tap.
	seen(w.desktop, caps,
		`{"id":N,"type":"peer.ping","body":{}}`,
		`{"id":N,"type":"share.list","body":{}}`,
		`{"id":N,"type":"st.open","body":{"type":"share.http","s":N,"head":{"kind":"provider","name":"corrallm","method":"POST","path":"/chat/completions","header":{"Content-Type":"application/json"}}}}`,
		`{"type":"st.data","body":{"s":N,"own":true,"n":1,"d":"QnsibW9kZWwiOiJzbWFsbCIsIm1lc3NhZ2VzIjpbXX0="}}`, // B{"model":"small","messages":[]}
		`{"type":"st.data","body":{"s":N,"own":true,"n":2,"d":"RQ=="}}`,                                         // E
	)
	// What desktop answered: hz's tap.
	seen(w.hz, caps,
		`{"re":N,"body":{"pong":true}}`,
		`{"re":N,"body":[{"kind":"provider","name":"corrallm","models":["small"],"capUSD":1,"today":{"usd":0,"calls":0}}]}`,
		`{"re":N,"body":{}}`,
		`{"type":"st.data","body":{"s":N,"n":1,"d":"SHsic3RhdHVzIjoyMDAsImhlYWRlciI6eyJDb250ZW50LVR5cGUiOiJhcHBsaWNhdGlvbi9qc29uIn19"}}`, // H{"status":200,...}
		`{"type":"st.close","body":{"s":N}}`,
	)
}
