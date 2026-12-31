// Command interop is the Go side of the desk's live cross-implementation
// test (desk/src/relay/interop.test.ts): it runs a relay, then, given a
// pairing code the desk's code issued, pairs a host through it (CPace, the
// desk's signed entries, its TOTP code), and serves that host's tunnel in
// front of a stand-in gateway (/agents, and /echo, a WebSocket echo). It
// speaks JSON lines: it prints {"relay": url}, reads {"code": …}, prints
// {"mailbox", "dh"} once the host is on the relay, and runs until stdin
// closes.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hostlink"
	"github.com/iodesystems/dun/internal/pairing"
	"github.com/iodesystems/dun/internal/relay"
)

func main() {
	log.SetOutput(os.Stderr)
	out := json.NewEncoder(os.Stdout)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	rs := relay.New(log.Printf)
	hello := map[string]string{}
	// -invite: an invite-only relay; it prints an invite (one use) with
	// its URL (desk/src/relay/admit.test.ts).
	if len(os.Args) > 1 && os.Args[1] == "-invite" {
		_, op, _ := ed25519.GenerateKey(rand.Reader)
		state, err := os.MkdirTemp("", "dun-interop-relay-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(state)
		if err := rs.EnableInvites([]ed25519.PublicKey{op.Public().(ed25519.PublicKey)}, state); err != nil {
			log.Fatal(err)
		}
		if hello["invite"], _, err = relay.MintInvite(op, time.Now().Add(time.Hour), 1); err != nil {
			log.Fatal(err)
		}
		// The invite names no user: the desk gives an email, whose domain
		// this stand-in says takes mail (no DNS in a test). No mailer: the
		// email stays unconfirmed.
		rs.Resolver = anyDomain{}
	}
	go func() { _ = http.Serve(ln, rs) }()
	relayURL := "http://" + ln.Addr().String()
	hello["relay"] = relayURL
	_ = out.Encode(hello)

	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() {
		return
	}
	var req struct{ Code string }
	if err := json.Unmarshal(in.Bytes(), &req); err != nil {
		log.Fatal(err)
	}
	code, err := pairing.ParseCode(req.Code)
	if err != nil {
		log.Fatal(err)
	}
	home, err := os.MkdirTemp("", "dun-interop-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(home)
	h, err := acpsys.OpenHost(home)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := pairing.PairHost(ctx, relayURL, code, "gohost", h, nil); err != nil {
		_ = out.Encode(map[string]string{"error": err.Error()})
		return
	}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/agents":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"host":"gohost","agents":[{"name":"fake","running":false}]}`)
		case "/echo":
			ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			for {
				t, b, err := ws.ReadMessage()
				if err != nil || ws.WriteMessage(t, b) != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer gw.Close()
	l := &hostlink.Link{Host: h, Relay: relayURL, Gateway: gw.URL, Token: "tok", Logf: log.Printf}
	go func() { _ = l.Run(ctx) }()
	for !l.Up() {
		time.Sleep(10 * time.Millisecond)
	}
	_ = out.Encode(map[string]any{"mailbox": h.Keys.Mailbox(), "dh": h.Keys.DHPub()})
	for in.Scan() {
	}
}

// anyDomain says every domain takes mail.
type anyDomain struct{}

var _ relay.Resolver = (*anyDomain)(nil)

func (anyDomain) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mx." + name + ".", Pref: 10}}, nil
}

func (anyDomain) LookupHost(context.Context, string) ([]string, error) {
	return []string{"192.0.2.1"}, nil
}
