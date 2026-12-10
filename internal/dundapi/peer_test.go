package dundapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/dundapi"
)

// /peer is another dund's: it reaches its handler with no token or cookie,
// and is not sent to dun.localhost from a bare loopback address.
func TestPeerPathIsOpen(t *testing.T) {
	svc, err := dund.New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	hit := 0
	h, err := dundapi.Handler(svc, dundapi.Options{Owner: "unix:1000", Peer: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit++
		w.WriteHeader(http.StatusTeapot)
	})})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, upgrade := range []bool{false, true} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/peer", nil)
		if upgrade {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		}
		resp, err := noRedirect().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusTeapot {
			t.Fatalf("upgrade %v: %d %s", upgrade, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if hit != 2 {
		t.Fatalf("handler ran %d times", hit)
	}
}
