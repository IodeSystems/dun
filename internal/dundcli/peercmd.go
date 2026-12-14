package dundcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/proto"
)

// Peer dunds, stage 1 (docs/multi-host.md): `dund status|name|connect|pair|
// unpair|peers`. The links live in the running dund, so these ask it
// (proto.DundPeer); with none running, status, name, peers and unpair read
// and write its files instead.

// PeerOps answers DundPeer from m (dund.Server.SetPeers).
func PeerOps(m *dundpeer.Manager) func(proto.DundPeer, func(proto.DundPeers)) error {
	return func(p proto.DundPeer, reply func(proto.DundPeers)) error {
		arg := strings.TrimSpace(p.Arg)
		switch p.Op {
		case "", "peers", "status":
			reply(peerState(m, ""))
		case "name":
			if err := m.SetName(arg); err != nil {
				return err
			}
			reply(peerState(m, "this dund is now called "+arg+" (peers keep the name they paired with)"))
		case "pair":
			rec, err := m.Approve(arg)
			if err != nil {
				return err
			}
			reply(peerState(m, fmt.Sprintf("paired with %s (key %s)", rec.Name, dundpeer.Fingerprint(rec.PubKey()))))
		case "address":
			said, err := addressOp(m.Dir(), arg)
			if err != nil {
				return err
			}
			m.NetworkChanged()
			reply(peerState(m, said))
		case "unpair":
			if err := m.Unpair(arg); err != nil {
				return err
			}
			reply(peerState(m, "unpaired "+arg+"; its link is closed"))
		case "connect":
			if arg == "" {
				return errors.New("connect needs host:port: the other dund's web listener (dun dund enable web there)")
			}
			ctx, cancel := context.WithTimeout(context.Background(), dundpeer.CodeTTL+time.Minute)
			defer cancel()
			addr, fp := connectArg(arg)
			rec, err := m.ConnectPinned(ctx, addr, fp, func(c dundpeer.Code) {
				st := peerState(m, "")
				st.Connect = &proto.DundPeerConnect{State: "waiting", Code: c.Code, Name: c.Name, Fingerprint: c.Fingerprint, Expires: c.Expires}
				reply(st)
			})
			st := peerState(m, "")
			if err != nil {
				st.Connect = &proto.DundPeerConnect{State: "failed", Error: err.Error()}
			} else {
				st.Connect = &proto.DundPeerConnect{State: "linked", Name: rec.Name, Fingerprint: dundpeer.Fingerprint(rec.PubKey())}
				st.Said = "linked with " + rec.Name
			}
			reply(st)
		default:
			return fmt.Errorf("dund peers: no op %q", p.Op)
		}
		return nil
	}
}

func peerState(m *dundpeer.Manager, said string) proto.DundPeers {
	st := proto.DundPeers{Name: m.Name(), Fingerprint: m.Fingerprint(), Build: m.Build(), Said: said,
		Candidates: dundpeer.WireCandidates(m.Candidates())}
	st.Addresses, _ = dundpeer.LoadAddresses(m.Dir())
	for _, p := range m.Peers() {
		st.Peers = append(st.Peers, peerInfo(p))
	}
	for _, w := range m.Waiting() {
		st.Waiting = append(st.Waiting, proto.DundPeerWaiting{Name: w.Name, Fingerprint: w.Fingerprint, Addr: w.Addr, Expires: w.Expires})
	}
	return st
}

// pairedHosts is the names of the peers that are dun-agent hosts: the
// machine a person runs cmd/dun-agent on joins the engine as a peer whose
// hello build says dun-agent (docs/multi-host.md, the host binary). While
// a host is offline its build is not known, and it is not listed.
func pairedHosts(st proto.DundPeers) []string {
	var out []string
	for _, p := range st.Peers {
		if strings.HasPrefix(p.Build, "dun-agent") {
			out = append(out, p.Name)
		}
	}
	return out
}

func peerInfo(p dundpeer.Status) proto.DundPeerInfo {
	return proto.DundPeerInfo{Name: p.Name, Claims: p.Claims, Fingerprint: p.Fingerprint, State: p.State, Addr: p.Addr,
		Dial: p.Dial, LastSeen: p.LastSeen, Build: p.Build, Error: p.Err, Path: p.Path, Proto: p.Proto, Older: p.Older,
		Candidates: dundpeer.WireCandidates(p.Candidates)}
}

// offlinePeers is DundPeers from the files, with no dund running: every
// peer offline.
func offlinePeers(dir string) (proto.DundPeers, error) {
	st := proto.DundPeers{Name: dundpeer.ReadName(dir), Fingerprint: dundpeer.PeekFingerprint(dir)}
	st.Addresses, _ = dundpeer.LoadAddresses(dir)
	for _, a := range st.Addresses {
		st.Candidates = append(st.Candidates, proto.DundPeerCandidate{Kind: dundpeer.KindTunnel, Addr: a, Dialable: true})
	}
	ps, err := dundpeer.LoadPeers(dir)
	for _, p := range ps {
		s := dundpeer.Status{Peer: p, State: dundpeer.StateOffline}
		if pub := p.PubKey(); pub != nil {
			s.Fingerprint = dundpeer.Fingerprint(pub)
		}
		st.Peers = append(st.Peers, peerInfo(s))
	}
	return st, err
}

// PeerCall asks the dund at sock for op, and hands each reply to each
// until it returns false. errNoDund: none answers.
func PeerCall(sock string, op proto.DundPeer, wait time.Duration, each func(proto.DundPeers) bool) error {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return errNoDund
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(proto.NewCommand("peer", &op)); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return err
		}
		if ev.Re != "peer" {
			continue
		}
		switch p := ev.Payload.(type) {
		case *proto.Ack:
			if p.Error != "" {
				return errors.New(p.Error)
			}
		case *proto.DundPeers:
			if !each(*p) {
				return nil
			}
		}
	}
}

// IsNoDund: PeerCall found no dund.
func IsNoDund(err error) bool { return errors.Is(err, errNoDund) }

func peerDir(l *loader) string { return filepath.Join(l.home, "dund") }

// peerAsk runs op on the running dund and prints its answer; offline, when
// not nil, runs instead when no dund answers.
func peerAsk(l *loader, out io.Writer, op proto.DundPeer, offline func() error) error {
	l.load()
	wait := 15 * time.Second
	if op.Op == "connect" {
		wait = dundpeer.CodeTTL + 2*time.Minute
	}
	err := PeerCall(l.socket(), op, wait, func(st proto.DundPeers) bool {
		if st.Connect != nil {
			fmt.Fprintln(out, dundpeer.FormatConnect(*st.Connect))
			if !dundpeer.ConnectDone(st) {
				return true
			}
			if st.Connect.State == "failed" {
				return false
			}
		}
		if st.Said != "" {
			fmt.Fprintln(out, st.Said)
		}
		if op.Op == "status" || op.Op == "peers" {
			fmt.Fprintln(out, dundpeer.FormatPeers(st))
			if hosts := pairedHosts(st); len(hosts) > 0 {
				fmt.Fprintf(out, "paired hosts: %s\n", strings.Join(hosts, ", "))
			}
		}
		return false
	})
	if IsNoDund(err) {
		if offline == nil {
			return errors.New("dund is not running (it keeps the links): dun dund serve, or dun dund service start")
		}
		return offline()
	}
	return err
}

func statusCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "this dund: its name, key fingerprint, whether it runs, and its peers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l.load()
			out := cmd.OutOrStdout()
			if pid, ok := Running(l.home); ok {
				// The pid alone said "running" while the socket was not
				// there yet (startup's rag warm-up) or not answering (Carl
				// 2026-12-09: status said running, every client said not).
				if c, err := net.DialTimeout("unix", l.socket(), 2*time.Second); err != nil {
					fmt.Fprintf(out, "dund: pid %d is up but its socket %s does not answer (%v): still starting (rag warm-up), or hung — `kill -QUIT %d` dumps its stacks to %s\n",
						pid, l.socket(), err, pid, filepath.Join(l.home, "dund.log"))
				} else {
					c.Close()
					fmt.Fprintf(out, "dund: running (pid %d), %s\n", pid, l.socket())
				}
			} else {
				fmt.Fprintln(out, "dund: not running")
			}
			if st, ok, _ := loadWebState(l.home); ok && st.Enabled {
				fmt.Fprintf(out, "web listener: %s (peers connect here: /peer)\n", st.Addr)
			} else {
				fmt.Fprintln(out, "web listener: off (dun dund enable web, for peers to connect here)")
			}
			return peerAsk(l, out, proto.DundPeer{Op: "status"}, func() error {
				st, err := offlinePeers(peerDir(l))
				fmt.Fprintln(out, dundpeer.FormatPeers(st))
				return err
			})
		},
	}
}

func peersCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "peers",
		Short: "the paired dunds: name, key, state (connected, offline, needs upgrade), address, last seen",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			return peerAsk(l, out, proto.DundPeer{Op: "peers"}, func() error {
				st, err := offlinePeers(peerDir(l))
				fmt.Fprintln(out, dundpeer.FormatPeers(st)+"\n(dund is not running: every peer is offline)")
				return err
			})
		},
	}
}

func nameCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "name [<name>]",
		Short: "this dund's name among its peers (default: the host name); with a name, set it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l.load()
			out := cmd.OutOrStdout()
			if len(args) == 0 {
				fmt.Fprintln(out, dundpeer.ReadName(peerDir(l)))
				return nil
			}
			return peerAsk(l, out, proto.DundPeer{Op: "name", Arg: args[0]}, func() error {
				if err := dundpeer.WriteName(peerDir(l), args[0]); err != nil {
					return err
				}
				fmt.Fprintln(out, "this dund is now called "+args[0])
				return nil
			})
		},
	}
}

// addressOp is `address [add|remove <url>]` on the files in dir; the line
// it says.
func addressOp(dir, arg string) (string, error) {
	op, addr, _ := strings.Cut(strings.TrimSpace(arg), " ")
	if op == "" {
		as, err := dundpeer.LoadAddresses(dir)
		if len(as) == 0 {
			return "no addresses set (dun dund address add <url>)", err
		}
		return "addresses: " + strings.Join(as, ", "), err
	}
	as, err := dundpeer.EditAddresses(dir, op, addr)
	if err != nil {
		return "", err
	}
	if len(as) == 0 {
		return "no addresses set now", nil
	}
	return "addresses: " + strings.Join(as, ", ") + " (announced to the peers)", nil
}

func addressCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "address [add|remove <url>]",
		Short: "the addresses this dund announces to its peers, beside its listener's (an hz or cloudflared URL, a host:port)",
		Long: "Peers dial a dund at any address it announces: its web listener's interface\n" +
			"addresses (LAN, public, Tailscale/ZeroTier/WireGuard), and the ones set here, such\n" +
			"as https://dund.example.com from hz or cloudflared in front of the listener. A\n" +
			"dund that announces none (a laptop) dials out only.",
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			arg := strings.Join(args, " ")
			if len(args) == 1 {
				return fmt.Errorf("address %s needs a URL or host:port", args[0])
			}
			return peerAsk(l, out, proto.DundPeer{Op: "address", Arg: arg}, func() error {
				said, err := addressOp(peerDir(l), arg)
				if err != nil {
					return err
				}
				fmt.Fprintln(out, said)
				return nil
			})
		},
	}
}

func connectCmd(l *loader) *cobra.Command {
	var fp string
	cmd := &cobra.Command{
		Use:   "connect <host:port | url | hub/peer> [--fp <fingerprint>]",
		Short: "link to another dund's web listener, pairing first: shows a code to type there",
		Long: "Dials ws://<host:port>/peer, the other dund's web listener (`dun dund enable web`\n" +
			"there; a tunnel such as ssh -L is fine, one way is enough). Not paired yet: it\n" +
			"shows a code and the other dund's key; on that host run `dun dund pair <code>`\n" +
			"within 5 minutes. Paired: the link stays up, and this dund redials it.\n\n" +
			"<hub>/<peer> pairs through the linked peer <hub> with its peer <peer> (a name it\n" +
			"lists, or a fingerprint): the hub forwards the sealed stream and sees no plain\n" +
			"text; the code is checked end to end, so the hub cannot stand in for either side.\n\n" +
			"--fp: link only with the dund whose key has this fingerprint (`dun dund status`\n" +
			"there prints it); any other is refused before a code is shown.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arg := args[0]
			if fp != "" {
				arg += " --fp " + fp
			}
			return peerAsk(l, cmd.OutOrStdout(), proto.DundPeer{Op: "connect", Arg: arg}, nil)
		},
	}
	cmd.Flags().StringVar(&fp, "fp", "", "the other dund's key fingerprint, to refuse any other")
	return cmd
}

// connectArg splits connect's Arg: the address, and the fingerprint after
// --fp, when there is one (`/dund connect <addr> --fp <fp>` says the same).
func connectArg(arg string) (addr, fp string) {
	addr, fp, _ = strings.Cut(arg, " --fp ")
	return strings.TrimSpace(addr), strings.TrimSpace(fp)
}

func pairCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "pair <code>",
		Short: "approve a waiting pairing by the code the other dund's connect shows",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return peerAsk(l, cmd.OutOrStdout(), proto.DundPeer{Op: "pair", Arg: args[0]}, nil)
		},
	}
}

func unpairCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "unpair <name>",
		Short: "forget a peer at once, closing its link",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			return peerAsk(l, out, proto.DundPeer{Op: "unpair", Arg: args[0]}, func() error {
				if err := dundpeer.RemovePeer(peerDir(l), args[0]); err != nil {
					return err
				}
				fmt.Fprintln(out, "unpaired "+args[0])
				return nil
			})
		},
	}
}
