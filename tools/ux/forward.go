package main

// bin/ux-desk play's way in: the container has no network (--network
// none), so the gateway's port is reached through a unix socket in a
// directory shared with the host.
//
//	ux forward -listen unix:/w/sock/gw.sock -to tcp:127.0.0.1:7477
//	    inside the container: each connection to the socket is the gateway's
//	ux playproxy -listen 127.0.0.1:0 -sock DIR/gw.sock -token-file DIR/token -url-file F
//	    on the host: an HTTP proxy to the socket, on the host's loopback
//	    only, with one route of its own, /_ux/signin?k=<nonce>, that signs
//	    the browser in and sends it to the desk.
//
// The sign-in is the proxy's, not the gateway's cookie: cookies do not
// keep to a port, so a dun_acp_token set on 127.0.0.1 here would replace
// the one of the person's real gateway on 127.0.0.1:7477. The link sets a
// cookie of the proxy's own (ux_play_<port>, the nonce); a request that
// carries it reaches the sandbox's gateway with its token as a bearer
// (internal/acpgw authorized), the way setup.json signs a walk in. The
// browser's own dun_acp_* cookies never reach the sandbox, and the
// sandbox's never reach the browser.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
)

// endpoint splits "unix:/path" or "tcp:host:port".
func endpoint(s string) (network, addr string, err error) {
	n, a, ok := strings.Cut(s, ":")
	if !ok || (n != "unix" && n != "tcp") || a == "" {
		return "", "", fmt.Errorf("%q: want unix:PATH or tcp:HOST:PORT", s)
	}
	return n, a, nil
}

func runForward(args []string) error {
	fs := flag.NewFlagSet("forward", flag.ExitOnError)
	listen := fs.String("listen", "", "unix:PATH or tcp:HOST:PORT")
	to := fs.String("to", "", "unix:PATH or tcp:HOST:PORT")
	_ = fs.Parse(args)
	ln, ld, err := endpoint(*listen)
	if err != nil {
		return err
	}
	tn, td, err := endpoint(*to)
	if err != nil {
		return err
	}
	if ln == "unix" {
		_ = os.Remove(ld)
	}
	l, err := net.Listen(ln, ld)
	if err != nil {
		return err
	}
	if ln == "unix" {
		// The host's user is another uid than the container's (a rootless
		// daemon maps them): it may connect.
		if err := os.Chmod(ld, 0o777); err != nil {
			return err
		}
	}
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			d, err := net.Dial(tn, td)
			if err != nil {
				log.Printf("ux forward: %v", err)
				return
			}
			defer d.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(d, c); done <- struct{}{} }()
			go func() { _, _ = io.Copy(c, d); done <- struct{}{} }()
			<-done
		}()
	}
}

// signinPath is playproxy's own route.
const signinPath = "/_ux/signin"

func runPlayProxy(args []string) error {
	fs := flag.NewFlagSet("playproxy", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:0", "the host's address (loopback)")
	sock := fs.String("sock", "", "the gateway's socket (ux forward's)")
	tokenFile := fs.String("token-file", "", "the gateway's token")
	urlFile := fs.String("url-file", "", "write the sign-in URL here once listening")
	_ = fs.Parse(args)
	b, err := os.ReadFile(*tokenFile)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(b))
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	if a, ok := l.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
		return errors.New("playproxy listens on the loopback only")
	}
	port := l.Addr().(*net.TCPAddr).Port
	h, err := playProxy(*sock, token, fmt.Sprintf("ux_play_%d", port))
	if err != nil {
		return err
	}
	u := fmt.Sprintf("http://%s%s?k=%s", l.Addr(), signinPath, h.nonce)
	if *urlFile != "" {
		if err := os.WriteFile(*urlFile+".tmp", []byte(u+"\n"), 0o600); err != nil {
			return err
		}
		if err := os.Rename(*urlFile+".tmp", *urlFile); err != nil {
			return err
		}
	}
	fmt.Println(u)
	return http.Serve(l, h)
}

type playHandler struct {
	nonce  string
	cookie string // the sign-in's cookie: its name
	token  string
	proxy  *httputil.ReverseProxy
}

// playProxy is the proxy to the gateway on sock, signing in with token
// those who carry the cookie named cookie.
func playProxy(sock, token, cookie string) (*playHandler, error) {
	nb := make([]byte, 12)
	if _, err := rand.Read(nb); err != nil {
		return nil, err
	}
	target, _ := url.Parse("http://gateway")
	rp := httputil.NewSingleHostReverseProxy(target)
	base := rp.Director
	rp.Director = func(r *http.Request) {
		host := r.Host
		base(r)
		r.Host = host // the gateway checks the Origin against the Host: the browser's
		// No cookie of the browser's reaches the sandbox (its real
		// gateway's token among them): the bearer is the sign-in.
		r.Header.Del("Cookie")
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rp.ModifyResponse = func(resp *http.Response) error {
		// Nor does the sandbox set one on 127.0.0.1 for every port.
		resp.Header.Del("Set-Cookie")
		return nil
	}
	rp.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	rp.FlushInterval = -1 // streams (server-sent events) as they come
	return &playHandler{nonce: hex.EncodeToString(nb), cookie: cookie, token: token, proxy: rp}, nil
}

func (h *playHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != signinPath {
		if c, err := r.Cookie(h.cookie); err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(h.nonce)) != 1 {
			http.Error(w, "open the sign-in link bin/ux-desk play printed", http.StatusUnauthorized)
			return
		}
		h.proxy.ServeHTTP(w, r)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("k")), []byte(h.nonce)) != 1 {
		http.Error(w, "not this sandbox's sign-in link (bin/ux-desk play prints it)", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: h.cookie, Value: h.nonce, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
	w.Header().Set("Cache-Control", "no-store")
	// A page, not a redirect, so the cookie is in place before the desk loads.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/"><title>signing in</title><a href="/">open the desk</a>`)
}
