// Command dun-acp serves a desk of ACP agents on many hosts. This is its
// gateway: it runs the agents in ~/.config/dun-acp/agents.json and serves
// each over ACP's WebSocket transport. Design: docs/dun-acp.md.
package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/bugreport"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/hostlink"
	"github.com/iodesystems/dun/internal/pairing"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/rtcpath"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/trustkp"
	"github.com/iodesystems/dun/internal/update"
	"golang.org/x/term"
)

const usage = `dun-acp: a desk of ACP agents on many hosts.

  dun-acp serve [--addr 127.0.0.1:7477] [--name NAME] [--desk DIR] [--origin URL]...
                [--oidc-issuer URL --oidc-client-id ID --oidc-allow EMAIL...]
      Run this host's gateway: the agents in agents.json and those found
      on the host (dun-acp agents; --detect=false: agents.json's only), each at
      /a/<name>/acp (ACP over WebSocket, transport RFD revision %s),
      and the list at /agents, and the desk at /. Every request but the
      desk's own files needs the token; the desk asks for it once.
      The hosts in hosts.json are relayed at /h/<host>/..., and /hosts
      lists them all; --name is this host's name (default: the host's).
      With --oidc-*, people may sign in with the identity provider
      instead (a public PKCE app); the token keeps working.
      --check checks the settings and exits, starting nothing: agents.json
      and hosts.json load; sign-in's issuer, client id and callback (an
      absolute URL that agrees with --addr); then, unless --offline, the
      issuer's discovery document and whether its authorize endpoint
      takes the client and callback. Whether the provider lists the
      callback is known for sure only from its console or one sign-in.
      With --relay URL (or the relay it was paired through), the host
      also dials that relay, so its system's devices reach it from
      anywhere through an end-to-end encrypted tunnel (docs/relay.md).
      It also listens on loopback (--direct-port, default any free
      port; -1: off), so a browser on this machine reaches it past the
      relay, and answers WebRTC offers inside the tunnel (--webrtc,
      default on; --stun URL, default the relay's), so a browser on any
      network it shares with the host (LAN, VPN) reaches it directly:
      the same tunnel, members only.
  dun-acp serve --hostless [--addr 127.0.0.1:7477] [--public-url URL] [--desk DIR]
                [--metrics-token-file FILE] [--origin URL]...
                [--invite-key PUB]... [--invite-keys-file FILE] [--state DIR]
                [--mail-config FILE] [--dev-mail-log] [--stun-addr :3478]
      Run the app with no host of its own: the desk and the relay
      (mailboxes, pairing) at /relay/..., /install.sh for new hosts,
      /healthz, and /metrics (with a bearer token). It holds no keys and
      sees no content. Self-host it at any address (docs/relay.md
      "Self-hosting"). With an invite key (dun-acp relay keygen) it is
      invite-only: only systems that redeemed an invite signed with it use
      it; its admissions are kept in --state (default relay/ in the home).
      Its mail settings (mail.json in --state, or --mail-config: SendGrid)
      let it confirm users' emails (docs/relay.md "Users"). With
      --stun-addr it answers STUN binding requests there, for the WebRTC
      path past NAT, and /relay/info names it.
  dun-acp relay keygen | invite | revoke | user set|show | systems
      The operator's invites, revocations and users for an invite-only
      relay, from the operator's own machine (dun-acp relay help).
  dun-acp pair CODE --relay URL [--name NAME]
      Join this host to a system: CODE is what the app shows under "Add a
      host"; the app confirms with the system's authenticator code.
  dun-acp system
      Print this host's system: its name, devices and hosts, and relay.
  dun-acp token
      Print the gateway's token (made on first use).
  dun-acp agents [install dun | rollback dun | default [ID]]
      The ACP agents on this host: agents.json's, the dun dun-acp manages,
      and dun, claude-agent-acp, codex-acp and gemini found on PATH, each
      verified with an ACP initialize. install dun puts dun from the
      newest signed release in dun-acp's own folder (not on PATH); dun-acp
      update keeps it up to date. default picks New session's agent.
  dun-acp hosts
      Print the hosts file's path and the hosts in it (never a token).
  dun-acp mcp-shim
      The browser's MCP server on stdio, for an agent that takes no HTTP
      servers: the gateway offers it in session/new with its environment.
  dun-acp update [--check] [--watch [DURATION]] [--restart auto|systemd|launchd|exit|none]
                 [--unit NAME] [--rollback]
      A release build installs the newest signed dun release's dun-acp
      over itself (the manifest's signature checked with the key built in,
      the archive's sha256 and size against it; never older), keeps the old
      one as dun-acp.prev, and restarts the gateway's service. --check only
      prints; --watch repeats every DURATION (1h); --rollback puts back
      dun-acp.prev. docs/relay.md "Updating".
  dun-acp service install [--unit dun-acp] [--update-timer [--update-every 1h]]
                          [--no-start] -- serve ARGS...
      Run "dun-acp serve ARGS" as a user service (systemd --user, or launchd),
      and with --update-timer the timer that runs dun-acp update.
  dun-acp trust scripts DIR | link … | host-key HEX | status
      A separate-user host's trust setup (install.sh --user runs it; its
      privileged steps are trust runs the person approves). docs/dun-acp.md
      "Trust: the one elevation".
  dun-acp version
      Print this build's version ("development build" when it is not a
      signed release's).

Files are in $DUN_ACP_HOME, else ~/.config/dun-acp: agents.json, in the
shape editors use:

  {"agent_servers": {"dun": {"command": "dun", "args": ["acp"]}}}

Each session gets its own agent process (stopped when idle, back on next
use); an agent may say "process": "shared", "idle_minutes": N, and
"instructions": {"route": "param"|"meta"|"arg"|"env"|"prompt"|"none", ...},
how the session's rules reach its system prompt (docs/dun-acp.md "MCP,
mcpx and rules (as built)").

mcp.json, this host's MCP servers and rules for every agent's sessions
(projects' and sessions' are beside it; the desk edits all three):

  {"servers": [{"id": "github", "command": "github-mcp-server", "args": ["stdio"],
                "env": ["GITHUB_PERSONAL_ACCESS_TOKEN=$GH_TOKEN"], "via": "mcpx"}],
   "rules": "Short text for every session's system prompt."}

browser.json, the browser for browser windows and agents' browser tools
(optional: one is found on PATH or in Playwright's cache):

  {"command": "/path/to/chrome", "no_sandbox": false, "cdp_url": ""}

and hosts.json, the other hosts' gateways, each with the path of a file
holding that gateway's token (its "dun-acp token"):

  {"hosts": {"box": {"url": "http://10.0.0.5:7477", "token_file": "box.token"}}}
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
	case "pair":
		err = pair(dir, os.Args[2:])
	case "relay":
		err = relayCmd(dir, os.Args[2:])
	case "system":
		err = system(dir)
	case "token":
		var t string
		if t, err = acpgw.LoadOrCreateToken(dir); err == nil {
			fmt.Println(t)
		}
	case "agents":
		err = agentsCmd(dir, os.Args[2:])
	case "hosts":
		err = hosts(dir)
	case "mcp-shim":
		err = acpgw.MCPShimFromEnv()
	case "update":
		err = updateCmd(dir, os.Args[2:])
	case "service":
		err = serviceCmd(dir, os.Args[2:])
	case "trust":
		err = trustCmd(dir, os.Args[2:])
	case "version", "--version":
		fmt.Println(versionLine())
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
	name := fs.String("name", "", "this host's name, as other gateways' hosts.json and the desk call it (default: the host's name)")
	unit := fs.String("unit", "dun-acp", "the gateway's service (service install --unit): its update timer is <unit>-update, which the desk's Updates may start")
	detect := fs.Bool("detect", true, "find the ACP agents on this host (PATH, the managed dun) beside agents.json's")
	logDays := fs.Int("log-days", acpgw.DefaultLogDays, "remove a session's log (logs/ in the home: full transcripts) untouched this many days, at startup; 0 keeps them")
	var origins multi
	fs.Var(&origins, "origin", "a page origin (scheme://host:port) allowed to connect, beside the gateway's own; repeatable")
	var apexes multi
	fs.Var(&apexes, "apex", "a name systems' origins hang off: each system is exactly <id>.<apex>, the apex itself the landing page; deeper names and unknown ids are refused (docs/relay.md \"One origin per system\"); repeatable (always: localhost; --hostless: also --public-url's host)")
	var oc acpgw.OIDCConfig
	fs.StringVar(&oc.Issuer, "oidc-issuer", "", "sign people in with this OpenID provider (e.g. https://id.iodesystems.com)")
	fs.StringVar(&oc.ClientID, "oidc-client-id", "", "the provider's client id for this gateway: a public app with PKCE, no secret")
	fs.Var((*multi)(&oc.Allow), "oidc-allow", "an email that may sign in; repeatable")
	fs.Var((*multi)(&oc.AllowGroups), "oidc-allow-group", "a group (in --oidc-groups-claim) whose members may sign in; repeatable")
	fs.Var((*multi)(&oc.AllowDomains), "oidc-allow-domain", "an email domain whose people may sign in; repeatable")
	fs.StringVar(&oc.GroupsClaim, "oidc-groups-claim", "groups", "the ID token's claim that holds the groups")
	fs.StringVar(&oc.Redirect, "oidc-redirect", "", "the callback the provider sends people back to (default: /auth/callback on the address the browser used)")
	hostless := fs.Bool("hostless", false, "run the app with no host of its own: the desk and the relay (docs/relay.md)")
	publicURL := fs.String("public-url", "", "--hostless: the app's public URL (https://dun.example.org); default: from each request, honouring X-Forwarded-Proto/Host")
	metricsTokenFile := fs.String("metrics-token-file", "", "--hostless: a file holding the bearer token /metrics requires (no file: /metrics is off)")
	relayURL := fs.String("relay", "", "dial this relay as a host of its system (default: the relay it was paired through; \"off\": none)")
	directPort := fs.Int("direct-port", 0, "with a relay: the loopback port this machine's browsers reach the host on directly, past the relay (0: any free port; -1: off)")
	webrtc := fs.Bool("webrtc", true, "with a relay: let the system's devices reach this host directly over WebRTC on any network they share (LAN, VPN, the internet with STUN), past the relay; signalled inside the tunnel")
	var stunURLs, stunAdvertise []string
	fs.Var((*multi)(&stunURLs), "stun", "with a relay: a STUN server (stun:host:port) for the WebRTC path; repeatable (default: the relay's, from /relay/info; none: host candidates only)")
	stunAddr := fs.String("stun-addr", "", "--hostless: answer STUN binding requests on this UDP address (e.g. :3478), and tell devices and hosts to use it (/relay/info)")
	fs.Var((*multi)(&stunAdvertise), "stun-url", "--hostless: a STUN server /relay/info names instead of stun:<public host>:<--stun-addr's port>; repeatable")
	var trustProxy multi
	fs.Var(&trustProxy, "trust-proxy", "--hostless: a proxy in front (an address or CIDR) whose X-Forwarded-For names a pairing wait's address (docs/relay.md \"The slot\"); repeatable (none: the peer's address)")
	var inviteKeys multi
	fs.Var(&inviteKeys, "invite-key", "--hostless: an operator's invite public key (dun-acp relay keygen); with any, the relay is invite-only; repeatable")
	inviteKeysFile := fs.String("invite-keys-file", "", "--hostless: a file of invite public keys, one a line (# comments); with any, the relay is invite-only")
	stateDir := fs.String("state", "", "--hostless: where an invite-only relay keeps its admissions (default: relay/ in dun-acp's home)")
	reporterConfig := fs.String("reporter-config", "", "where the desk's bug reports and error logs go: a JSON file (kind aw4: url, ingest_key_file, label); default reporter.json in dun-acp's home if there, else none (Copy and Download only)")
	mailConfig := fs.String("mail-config", "", "--hostless: the relay's mail settings, to confirm users' emails (default: mail.json in --state; none: emails stay unconfirmed; docs/relay.md \"Users\")")
	devMailLog := fs.Bool("dev-mail-log", false, "--hostless: allow the \"log\" mail provider, which writes confirmation codes to the log (development only)")
	checkOnly := fs.Bool("check", false, "check these settings, then exit: agents.json and hosts.json load, and sign-in (--oidc-*) offline, then against the provider")
	offline := fs.Bool("offline", false, "with --check: do not reach the identity provider")
	_ = fs.Parse(args)
	unitSet := ""
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "unit" {
			unitSet = *unit
		}
	})
	// This gateway (gateway.go): the unit it runs in, else service.json's.
	gw := resolveGateway(dir, unitSet, true, thisWorld())
	*unit = gw.Unit
	sink, err := loadReporter(dir, *reporterConfig)
	if err != nil {
		return err
	}
	if *hostless {
		inv := inviteOpts{keys: inviteKeys, keysFile: *inviteKeysFile, state: *stateDir, mailConfig: *mailConfig, devMailLog: *devMailLog}
		if inv.state == "" {
			inv.state = filepath.Join(dir, "relay")
		}
		if inv.mailConfig == "" {
			inv.mailConfig = filepath.Join(inv.state, relay.MailConfigFile)
		}
		return serveHostless(gw, *addr, *desk, origins, apexes, *publicURL, *metricsTokenFile, inv, sink, stunOpts{addr: *stunAddr, urls: stunAdvertise}, trustProxy)
	}
	if err := oc.Check(); err != nil {
		return err
	}
	if *checkOnly {
		if *hostless {
			return errors.New("serve --check: checks a host gateway's settings; --hostless has none it checks")
		}
		return serveCheck(dir, *addr, oc, !*offline)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	live := newLive(dir) // running.json, for an update's check (proof.go)
	srv, ln, s, _, err := startGateway(ctx, dir, gatewayOpts{
		addr: *addr, desk: *desk, name: *name, gw: gw, detect: *detect,
		logDays: *logDays, origins: origins, apexes: apexes, oc: oc,
		relayURL: *relayURL, directPort: *directPort, webrtc: *webrtc,
		stunURLs: stunURLs, sink: sink, live: live,
	})
	if err != nil {
		return err
	}
	live.listening(selfURL(ln.Addr()))
	if updatable() {
		startCheck(gw, newRestarter()) // a build this home has not proved is checked
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(sctx)
		cancel()
	}
	s.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// gatewayOpts are serve's settings for one host gateway. A zero relayURL
// (or "off") with a host in no system starts no relay link: the plain
// local origin (127.0.0.1 or a LAN address), with the gateway's token as
// the only credential.
type gatewayOpts struct {
	addr       string
	desk       string
	name       string
	gw         gateway // which gateway (gateway.go); its unit's update timer is <unit>-update
	detect     bool
	logDays    int
	origins    []string
	apexes     []string
	oc         acpgw.OIDCConfig
	relayURL   string
	directPort int
	webrtc     bool
	stunURLs   []string
	sink       bugreport.Sink
	live       *liveState // running.json's writer; nil writes none
}

// startGateway builds and listens for a host gateway the way serve does:
// agents.json (missing: none), the token (made on first use), hosts.json
// (missing: no other hosts), the desk, detection and OIDC only when
// asked, and the system host, trust and relay link — the link only when
// a relay is configured and this host has joined a system. It returns
// the server and its listener; the caller serves and shuts them down.
func startGateway(ctx context.Context, dir string, o gatewayOpts) (*http.Server, net.Listener, *acpgw.Server, *acpsys.Host, error) {
	cfgPath := filepath.Join(dir, "agents.json")
	cfg, err := acpgw.LoadConfig(cfgPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	tok, err := acpgw.LoadOrCreateToken(dir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	s := acpgw.NewServer(cfg, tok, log.Printf)
	s.Origins = o.origins
	s.Home = dir
	s.LogDays = o.logDays
	s.UseDund()
	s.Version, s.Release = version, released()
	s.ChannelName = func() string { return channelName(dir) }
	s.SetReporter(o.sink)
	acpgw.ClientVersion = version
	s.PruneLogs()
	if o.name == "" {
		if o.name, err = acpgw.DefaultName(); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	if !acpgw.ValidName(o.name) {
		return nil, nil, nil, nil, fmt.Errorf("--name %q: letters, digits, '.', '_' and '-', up to 64", o.name)
	}
	s.Name = o.name
	hostsPath := filepath.Join(dir, "hosts.json")
	hs, err := acpgw.LoadHosts(hostsPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := s.SetHosts(hs); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%s: %w", hostsPath, err)
	}
	s.HostsPath = hostsPath
	if o.desk != "" {
		if _, err := os.Stat(filepath.Join(o.desk, "index.html")); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("--desk %s: no index.html", o.desk)
		}
		s.Desk = os.DirFS(o.desk)
	} else if d, ok := acpgw.EmbeddedDesk(); ok {
		s.Desk = d
	}
	if o.oc.On() {
		if err := s.EnableOIDC(o.oc); err != nil {
			return nil, nil, nil, nil, err
		}
		cb := o.oc.Redirect
		if cb == "" {
			cb = acpgw.CallbackFor(o.addr)
		}
		if err := s.PreflightOIDC(context.Background(), cb); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("sign-in: %w", err)
		}
		log.Printf("dun-acp: sign-in with %s (client %s, callback %s)", o.oc.Issuer, o.oc.ClientID, cb)
	}
	if o.detect {
		m := managedDun(dir)
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		d := newDetector(dir, m)
		d.Logf = log.Printf
		s.EnableDetection(dctx, d, m)
		cancel()
		if u := gatewayUpdates(dir, o.gw, d.Env); u != nil {
			s.EnableUpdates(u)
		}
	}
	ln, err := net.Listen("tcp", o.addr)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	s.SetSelfURL(selfURL(ln.Addr()))
	s.StartLoops()
	s.StartPush()
	go s.WakeDund(context.Background())
	sysHost, err := acpsys.OpenHost(dir)
	if err != nil {
		ln.Close()
		return nil, nil, nil, nil, err
	}
	sysHost.SetDesk(selfURL(ln.Addr()))
	srv := &http.Server{Handler: sysorigin.Guard(sysHost.Label, sysorigin.Apexes(o.apexes).With(), s), ReadHeaderTimeout: 10 * time.Second}
	nAgents := s.AgentCount()
	log.Printf("%s: gateway %s at http://%s, %d agents (%d from %s), %d other hosts; token: dun-acp token", versionLine(), s.Name, ln.Addr(), nAgents, len(cfg.Agents), cfgPath, len(hs))
	if nAgents == 0 {
		log.Printf("dun-acp: no ACP agents here: the desk offers to install dun (dun-acp agents install dun), or add them to %s", cfgPath)
	}
	sysHost.OnLogChange(func() { s.SystemChanged(ctx) })
	s.EnableSandboxes(sysHost, sysHost.Keys.SignPub())
	s.EnableAgentData(func(id string) bool { return dunconfig.LoadConfig().AgentBlessed(id) })
	kp := enableKeypart(ctx, dir, s, sysHost)
	if err := enableTrust(ctx, dir, s, sysHost, kp); err != nil {
		log.Printf("dun-acp: trust: %v (the host's privileged steps are off)", err)
	}
	if err := startLink(ctx, sysHost, o.relayURL, selfURL(ln.Addr()), tok, linkOpts{directPort: o.directPort, origins: o.origins, webrtc: o.webrtc, stun: o.stunURLs, keypart: kp, live: o.live}); err != nil {
		ln.Close()
		return nil, nil, nil, nil, err
	}
	return srv, ln, s, sysHost, nil
}

// selfURL is where an agent on this host reaches the gateway: its
// listening address, a wildcard one as loopback.
func selfURL(a net.Addr) string {
	host, port, err := net.SplitHostPort(a.String())
	if err != nil {
		return "http://" + a.String()
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
		if ip != nil && ip.To4() == nil {
			host = "::1"
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

// serveCheck is serve --check: what a start would load, and sign-in
// (acpgw.CheckOIDC), said line by line; it starts nothing.
func serveCheck(dir, addr string, oc acpgw.OIDCConfig, online bool) error {
	cfgPath := filepath.Join(dir, "agents.json")
	if _, err := acpgw.LoadConfig(cfgPath); err != nil {
		return err
	}
	fmt.Printf("agents: %s loads\n", cfgPath)
	hostsPath := filepath.Join(dir, "hosts.json")
	hs, err := acpgw.LoadHosts(hostsPath)
	if err != nil {
		return err
	}
	if err := acpgw.NewServer(acpgw.Config{}, "check", nil).SetHosts(hs); err != nil {
		return fmt.Errorf("%s: %w", hostsPath, err)
	}
	fmt.Printf("hosts: %s loads (%d)\n", hostsPath, len(hs))
	notes, err := acpgw.CheckOIDC(context.Background(), oc, addr, online)
	for _, n := range notes {
		fmt.Println(n)
	}
	if err != nil {
		return err
	}
	fmt.Println("serve --check: ok")
	return nil
}

func hosts(dir string) error {
	p := filepath.Join(dir, "hosts.json")
	hs, err := acpgw.LoadHosts(p)
	if err != nil {
		return err
	}
	fmt.Println(p)
	if len(hs) == 0 {
		fmt.Println("  (no other hosts)")
	}
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("  %s: %s\n", n, hs[n].URL)
	}
	return nil
}

// startLink dials the host's relay when it is in a system (hostlink).
// linkOpts are serve's flags for the host's relay link.
type linkOpts struct {
	directPort int
	origins    []string
	webrtc     bool
	stun       []string
	keypart    *trustkp.Service // the split key's ceremonies (nil: off)
	live       *liveState       // told the relay and the link's state
}

func startLink(ctx context.Context, h *acpsys.Host, relayURL, self, token string, o linkOpts) error {
	if relayURL == "off" {
		return nil
	}
	if relayURL == "" {
		relayURL = h.Relay()
	}
	if relayURL == "" {
		return nil
	}
	if !h.Joined() {
		if r := h.Removal(); r != nil {
			log.Printf("dun-acp: this host was removed from its system %q%s, so it does not dial %s. To rejoin: dun-acp pair <code> --relay %s (the code from the app's Add a host)", r.System, removalWords(r), relayURL, relayURL)
			return nil
		}
		log.Printf("dun-acp: --relay %s, but this host is in no system yet: dun-acp pair <code> --relay %s", relayURL, relayURL)
		return nil
	}
	l := &hostlink.Link{Host: h, Relay: relayURL, Gateway: self, Token: token, Logf: log.Printf,
		DirectPort: o.directPort, Origins: o.origins, NoWebRTC: !o.webrtc, STUN: o.stun, Version: version, Release: released()}
	if o.keypart != nil {
		l.Keypart = o.keypart
	}
	if o.live != nil {
		o.live.linkTo(relayURL)
		l.OnUp = o.live.linkUp
	}
	go func() { _ = l.Run(ctx) }()
	return nil
}

// serveHostless is serve --hostless: the desk and the relay, no agents.
// inviteOpts are serve --hostless's invite flags.
type inviteOpts struct {
	keys     []string
	keysFile string
	state    string
	// mailConfig is the mail settings' file (relay.MailConfig); devMailLog
	// allows its log provider.
	mailConfig string
	devMailLog bool
}

func (o inviteOpts) load() ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for _, k := range o.keys {
		pk, err := relay.ParsePublicKey(k)
		if err != nil {
			return nil, fmt.Errorf("--invite-key: %w", err)
		}
		out = append(out, pk)
	}
	if o.keysFile != "" {
		b, err := os.ReadFile(o.keysFile)
		if err != nil {
			return nil, fmt.Errorf("--invite-keys-file: %w", err)
		}
		ks, err := relay.ParsePublicKeys(string(b))
		if err != nil {
			return nil, fmt.Errorf("--invite-keys-file %s: %w", o.keysFile, err)
		}
		if len(ks) == 0 {
			return nil, fmt.Errorf("--invite-keys-file %s: no keys in it", o.keysFile)
		}
		out = append(out, ks...)
	}
	return out, nil
}

// stunOpts are serve --hostless's STUN flags.
type stunOpts struct {
	addr string
	urls []string
}

func serveHostless(gw gateway, addr, desk string, origins, apexes []string, publicURL, metricsTokenFile string, inv inviteOpts, sink bugreport.Sink, so stunOpts, trustProxy []string) error {
	dir := gw.Home
	rs := relay.New(log.Printf)
	for _, v := range trustProxy {
		p, err := relay.ParseTrustProxy(v)
		if err != nil {
			return fmt.Errorf("--trust-proxy: %w", err)
		}
		rs.TrustProxies = append(rs.TrustProxies, p)
	}
	rs.STUN = so.urls
	if so.addr != "" {
		pc, err := net.ListenPacket("udp", so.addr)
		if err != nil {
			return fmt.Errorf("--stun-addr: %w", err)
		}
		defer pc.Close()
		rs.STUNPort = pc.LocalAddr().(*net.UDPAddr).Port
		go func() {
			if err := rtcpath.ServeSTUN(pc); err != nil {
				log.Printf("dun-acp: the STUN responder stopped: %v", err)
			}
		}()
		log.Printf("dun-acp: answering STUN binding requests on udp %s (the WebRTC path's server-reflexive candidates)", pc.LocalAddr())
	}
	keys, err := inv.load()
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		if err := rs.EnableInvites(keys, inv.state); err != nil {
			return fmt.Errorf("--state %s: %w", inv.state, err)
		}
		m, err := relay.LoadMailer(inv.mailConfig, log.Printf)
		if err != nil {
			return fmt.Errorf("--mail-config: %w", err)
		}
		if m != nil {
			if err := rs.SetMailer(m, inv.devMailLog); err != nil {
				return fmt.Errorf("--mail-config %s: %w", inv.mailConfig, err)
			}
			log.Printf("dun-acp: the relay mails email confirmation codes (%s)", inv.mailConfig)
		} else {
			log.Printf("dun-acp: no mail settings (%s): self-registered users' emails stay unconfirmed", inv.mailConfig)
		}
	}
	rs.Origins = origins
	rs.Version, rs.Release = version, released()
	if c := releaseChecker(dir); c != nil {
		plat := update.Platform(runtime.GOOS, runtime.GOARCH)
		rs.Latest = func() string {
			c.Kick() // in the background, when due
			if m := c.Last().Manifest; m != nil {
				if a, _, ok := m.File("dun-acp", plat); ok {
					return a.Version
				}
			}
			return ""
		}
	}
	keyFile, _, _ := updateSource()
	if keys, err := update.ParseKeys(keyFile); err == nil {
		for _, k := range keys {
			rs.ReleaseKeys = append(rs.ReleaseKeys, k.Line())
		}
	}
	if publicURL != "" {
		u, err := url.Parse(publicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
			return fmt.Errorf("--public-url %q: an http(s) URL with no path, e.g. https://dun.example.org", publicURL)
		}
		rs.PublicURL = strings.TrimRight(publicURL, "/")
	}
	if metricsTokenFile != "" {
		b, err := os.ReadFile(metricsTokenFile)
		if err != nil {
			return fmt.Errorf("--metrics-token-file: %w", err)
		}
		if rs.MetricsToken = strings.TrimSpace(string(b)); len(rs.MetricsToken) < 16 {
			return errors.New("--metrics-token-file: the token is shorter than 16 characters")
		}
	}
	var d http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the desk is not built in (make desk; or serve --desk DIR)", http.StatusNotFound)
	})
	// The app's page is what every device trusts with its keys and its
	// tunnels' plaintext (docs/relay.md "Where the desk's code comes from"):
	// a release serves only the desk built into it, the one its signed
	// manifest's sha256 covers. A development build may serve any, and
	// says "development build" in the app.
	if desk != "" && released() {
		return fmt.Errorf("--desk %s: a release serves only the desk built into it (signed with the release); --desk is for a development build", desk)
	}
	if desk != "" {
		if _, err := os.Stat(filepath.Join(desk, "index.html")); err != nil {
			return fmt.Errorf("--desk %s: no index.html", desk)
		}
		d = acpgw.DeskHandler(os.DirFS(desk))
	} else if fsys, ok := acpgw.EmbeddedDesk(); ok {
		d = acpgw.DeskHandler(fsys)
	}
	reports := hostlessReports(rs, sink, version)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if relay.Handles(r.URL.Path) {
			rs.ServeHTTP(w, r)
			return
		}
		if bugreport.Handles(r.URL.Path) {
			reports.ServeHTTP(w, r) // reporter.go
			return
		}
		d.ServeHTTP(w, r)
	})
	// An origin per system: <id>.<apex> for the apexes (docs/relay.md "One
	// origin per system"); /healthz on any one-label name under one.
	ap := sysorigin.Apexes(apexes).With(sysorigin.Base(publicURL))
	routed := sysorigin.App(ap, h) // any id gets the app: docs/relay.md "An id the relay does not admit gets the app"
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: routed, ReadHeaderTimeout: 10 * time.Second}
	live := newLive(dir) // no host routes: its /healthz is what a check asks
	live.r.Hostless = true
	live.listening(selfURL(ln.Addr()))
	if updatable() {
		startCheck(gw, newRestarter())
	}
	pub := rs.PublicURL
	if pub == "" {
		pub = "(from each request)"
	}
	log.Printf("%s: hostless at http://%s, public URL %s: the desk, the relay (/relay/), /install.sh, /healthz; /metrics %s", versionLine(), ln.Addr(), pub, map[bool]string{true: "on (bearer token)", false: "off"}[rs.MetricsToken != ""])
	log.Printf("dun-acp: systems' origins: <id>.<apex> for %s", strings.Join(ap, ", "))
	if rs.InviteOnly() {
		n, _ := rs.Admitted()
		log.Printf("dun-acp: the relay is invite-only: %d invite key(s), %d system(s) admitted, admissions in %s", len(keys), n, filepath.Join(inv.state, relay.AdmitFile))
	} else {
		log.Printf("dun-acp: the relay is open: anyone who reaches it may register hosts and open codes (--invite-key makes it invite-only)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(sctx)
		cancel()
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// pair is dun-acp pair CODE --relay URL: join this host to a system. With
// no code it shows one for the device already in to scan (pairShow).
func pair(dir string, args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	relayURL := fs.String("relay", "", "the relay the app is on (its address)")
	name := fs.String("name", "", "this host's name in the system (default: the host's)")
	qr := fs.String("qr", "", "with no code: \"plain\" prints the link only, no QR (also with NO_COLOR set, or stdout not a terminal)")
	var code string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		code, args = args[0], args[1:]
	}
	_ = fs.Parse(args)
	if code == "" && fs.NArg() > 0 {
		code = fs.Arg(0)
	}
	if *relayURL == "" {
		return errors.New("usage: dun-acp pair [CODE] --relay URL [--name NAME] [--qr plain]")
	}
	if *qr != "" && *qr != "plain" {
		return fmt.Errorf("--qr %q: the one value is plain", *qr)
	}
	var c pairing.Code
	var err error
	if code != "" {
		if c, err = pairing.ParseCode(code); err != nil {
			return err
		}
	} else if !fromTerminal() {
		return errNoTerminal
	}
	if *name == "" {
		if *name, err = acpgw.DefaultName(); err != nil {
			return err
		}
	}
	if !acpgw.ValidName(*name) {
		return fmt.Errorf("--name %q: letters, digits, '.', '_' and '-', up to 64", *name)
	}
	h, err := acpsys.OpenHost(dir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var sys string
	if code == "" {
		ansi := *qr == "" && os.Getenv("NO_COLOR") == "" && term.IsTerminal(int(os.Stdout.Fd()))
		sys, err = pairShow(ctx, os.Stdout, os.Stdin, ansi, *relayURL, *name, h)
	} else {
		log.Printf("dun-acp: pairing as %q through %s; confirm it in the app", *name, *relayURL)
		sys, err = pairing.PairHost(ctx, *relayURL, c, *name, h, printNumber(os.Stdout))
	}
	if err != nil {
		return fmt.Errorf("pairing: %w", err)
	}
	log.Printf("dun-acp: paired: %s is a host of the system %q; serve dials %s", *name, sys, *relayURL)
	return nil
}

// system prints the host's system.
func system(dir string) error {
	h, err := acpsys.OpenHost(dir)
	if err != nil {
		return err
	}
	fmt.Printf("this host's mailbox: %s\n", h.Keys.Mailbox())
	st := h.State()
	if st == nil {
		fmt.Println("in no system yet (dun-acp pair <code> --relay <url>)")
		return nil
	}
	fmt.Printf("system %q, relay %s, origin label %s\n", st.Name, h.Relay(), h.Label())
	if lc := h.LogCopy(); lc != nil {
		seq := uint64(0)
		if lc.Checkpoint != nil {
			seq = lc.Checkpoint.Seq
		}
		fmt.Printf("  the membership log: checkpoint %d, %d entries after it\n", seq, len(lc.Entries))
	} else if st.Len > 0 {
		fmt.Printf("  the list: %d entries\n", st.Len)
	}
	for _, m := range st.Members {
		fmt.Printf("  %-6s %-24s %s\n", m.Kind, m.Name, acpsys.MailboxID(m.Key)[:12])
	}
	if r := h.Removal(); r != nil {
		relayURL := h.Relay()
		if relayURL == "" {
			relayURL = "<url>"
		}
		if r.Relay != "" {
			fmt.Printf("removed: the relay %s says a device of this system removed this host (first refused %s); it asks the relay again hourly\n", r.Relay, r.At.Local().Format("2006-01-02 15:04"))
		} else {
			fmt.Printf("removed: this host is no longer in the system%s; it does not dial the relay\n", removalWords(r))
		}
		fmt.Printf("to rejoin it: in the app, Add a host, then here: dun-acp pair <code> --relay %s\n", relayURL)
	}
	return nil
}

// removalWords says who removed the host, and when.
func removalWords(r *acpsys.Removal) string {
	s := ""
	if r.By != "" {
		s = " by " + r.By
	}
	if !r.At.IsZero() {
		s += " on " + r.At.Local().Format("2006-01-02 15:04")
	}
	return s
}
