// Command dun-acp serves a desk of ACP agents on many hosts. This is its
// gateway: it runs the agents in ~/.config/dun-acp/agents.json and serves
// each over ACP's WebSocket transport. Design: docs/dun-acp.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
)

const usage = `dun-acp: a desk of ACP agents on many hosts.

  dun-acp serve [--addr 127.0.0.1:7477] [--desk DIR] [--origin URL]...
                [--oidc-issuer URL --oidc-client-id ID --oidc-allow EMAIL...]
      Run this host's gateway: the agents in agents.json, each at
      /a/<name>/acp (ACP over WebSocket, transport RFD revision %s),
      and the list at /agents, and the desk at /. Every request but the
      desk's own files needs the token; the desk asks for it once.
      With --oidc-*, people may sign in with the identity provider
      instead (a public PKCE app); the token keeps working.
  dun-acp token
      Print the gateway's token (made on first use).
  dun-acp agents
      Print the agents file's path and the agents in it.

Files are in $DUN_ACP_HOME, else ~/.config/dun-acp: agents.json, in the
shape editors use:

  {"agent_servers": {"dun": {"command": "dun", "args": ["acp"]}}}
`

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, acpgw.RFDRevision)
		os.Exit(2)
	}
	dir, err := acpgw.DefaultDir()
	if err != nil {
		log.Fatalf("dun-acp: %v", err)
	}
	switch os.Args[1] {
	case "serve":
		err = serve(dir, os.Args[2:])
	case "token":
		var t string
		if t, err = acpgw.LoadOrCreateToken(dir); err == nil {
			fmt.Println(t)
		}
	case "agents":
		err = agents(dir)
	case "-h", "--help", "help":
		fmt.Printf(usage, acpgw.RFDRevision)
	default:
		fmt.Fprintf(os.Stderr, "dun-acp: no command %q\n\n"+usage, os.Args[1], acpgw.RFDRevision)
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("dun-acp: %v", err)
	}
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func serve(dir string, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7477", "where to listen; a non-loopback address is reachable by others, token or not")
	desk := fs.String("desk", "", "serve the desk from this built directory (desk/dist) instead of the one built in")
	var origins multi
	fs.Var(&origins, "origin", "a page origin (scheme://host:port) allowed to connect, beside the gateway's own; repeatable")
	var oc acpgw.OIDCConfig
	fs.StringVar(&oc.Issuer, "oidc-issuer", "", "sign people in with this OpenID provider (e.g. https://id.iodesystems.com)")
	fs.StringVar(&oc.ClientID, "oidc-client-id", "", "the provider's client id for this gateway: a public app with PKCE, no secret")
	fs.Var((*multi)(&oc.Allow), "oidc-allow", "an email that may sign in; repeatable")
	fs.Var((*multi)(&oc.AllowGroups), "oidc-allow-group", "a group (in --oidc-groups-claim) whose members may sign in; repeatable")
	fs.Var((*multi)(&oc.AllowDomains), "oidc-allow-domain", "an email domain whose people may sign in; repeatable")
	fs.StringVar(&oc.GroupsClaim, "oidc-groups-claim", "groups", "the ID token's claim that holds the groups")
	fs.StringVar(&oc.Redirect, "oidc-redirect", "", "the callback the provider sends people back to (default: /auth/callback on the address the browser used)")
	_ = fs.Parse(args)
	if err := oc.Check(); err != nil {
		return err
	}

	cfgPath := filepath.Join(dir, "agents.json")
	cfg, err := acpgw.LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	tok, err := acpgw.LoadOrCreateToken(dir)
	if err != nil {
		return err
	}
	s := acpgw.NewServer(cfg, tok, log.Printf)
	s.Origins = origins
	s.Home = dir
	if *desk != "" {
		if _, err := os.Stat(filepath.Join(*desk, "index.html")); err != nil {
			return fmt.Errorf("--desk %s: no index.html", *desk)
		}
		s.Desk = os.DirFS(*desk)
	} else if d, ok := acpgw.EmbeddedDesk(); ok {
		s.Desk = d
	}
	if oc.On() {
		if err := s.EnableOIDC(oc); err != nil {
			return err
		}
		cb := oc.Redirect
		if cb == "" {
			cb = callbackFor(*addr)
		}
		if err := s.PreflightOIDC(context.Background(), cb); err != nil {
			return fmt.Errorf("sign-in: %w", err)
		}
		log.Printf("dun-acp: sign-in with %s (client %s, callback %s)", oc.Issuer, oc.ClientID, cb)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	hs := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("dun-acp: gateway at http://%s, %d agents from %s; token: dun-acp token", ln.Addr(), len(cfg.Agents), cfgPath)
	if len(cfg.Agents) == 0 {
		log.Printf("dun-acp: no agents yet; add them to %s", cfgPath)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = hs.Shutdown(sctx)
		cancel()
	}
	s.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// callbackFor is the callback a browser on this host uses for a gateway
// listening on addr: the preflight's guess when --oidc-redirect is not
// given. A wildcard address is reached as localhost.
func callbackFor(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + "/auth/callback"
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + "/auth/callback"
}

func agents(dir string) error {
	p := filepath.Join(dir, "agents.json")
	cfg, err := acpgw.LoadConfig(p)
	if err != nil {
		return err
	}
	fmt.Println(p)
	if len(cfg.Agents) == 0 {
		fmt.Println("  (no agents)")
	}
	for _, n := range cfg.Names() {
		a := cfg.Agents[n]
		fmt.Printf("  %s: %s %s\n", n, a.Command, strings.Join(a.Args, " "))
	}
	return nil
}
