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
	"text/tabwriter"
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
			rec, err := m.Connect(ctx, arg, func(c dundpeer.Code) {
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
	st := proto.DundPeers{Name: m.Name(), Fingerprint: m.Fingerprint(), Said: said}
	for _, p := range m.Peers() {
		st.Peers = append(st.Peers, peerInfo(p))
	}
	for _, w := range m.Waiting() {
		st.Waiting = append(st.Waiting, proto.DundPeerWaiting{Name: w.Name, Fingerprint: w.Fingerprint, Addr: w.Addr, Expires: w.Expires})
	}
	return st
}

func peerInfo(p dundpeer.Status) proto.DundPeerInfo {
	return proto.DundPeerInfo{Name: p.Name, Claims: p.Claims, Fingerprint: p.Fingerprint, State: p.State, Addr: p.Addr,
		Dial: p.Dial, LastSeen: p.LastSeen, Build: p.Build, Error: p.Err}
}

// offlinePeers is DundPeers from the files, with no dund running: every
// peer offline.
func offlinePeers(dir string) (proto.DundPeers, error) {
	st := proto.DundPeers{Name: dundpeer.ReadName(dir), Fingerprint: dundpeer.PeekFingerprint(dir)}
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

// ConnectDone: a connect's reply that ends it.
func ConnectDone(st proto.DundPeers) bool { return st.Connect == nil || st.Connect.State != "waiting" }

// FormatPeers is DundPeers for a person: this dund, its peers, and the
// pairings that wait here.
func FormatPeers(st proto.DundPeers) string {
	var b strings.Builder
	key := st.Fingerprint
	if key == "" {
		key = "(made at dund's first start)"
	}
	fmt.Fprintf(&b, "this dund: %s  key %s\n", st.Name, key)
	if len(st.Peers) == 0 {
		b.WriteString("no peers: pair one with dun dund connect <host:port> (or /dund connect)\n")
	} else {
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PEER\tKEY\tSTATE\tADDRESS\tLAST SEEN")
		var why []string
		for _, p := range st.Peers {
			name := p.Name
			if p.Claims != "" {
				name += " (calls itself " + p.Claims + ")"
			}
			state := p.State
			if p.Error != "" && p.State == dundpeer.StateOffline {
				why = append(why, "  "+p.Name+": "+p.Error)
			}
			addr := p.Addr
			if addr != "" && !p.Dial {
				addr = "from " + addr
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", name, p.Fingerprint, state, orDash(addr), seen(p.LastSeen))
		}
		_ = w.Flush()
		for _, l := range why {
			b.WriteString(l + "\n")
		}
	}
	for _, p := range st.Waiting {
		fmt.Fprintf(&b, "waiting here: %s (key %s) from %s asks to pair until %s: dun dund pair <the code its connect shows>\n",
			p.Name, p.Fingerprint, p.Addr, p.Expires.Local().Format("15:04:05"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatConnect is a connect's progress.
func FormatConnect(c proto.DundPeerConnect) string {
	switch c.State {
	case "waiting":
		return fmt.Sprintf("pairing with %s (key %s)\n\n  code: %s\n\nOn %s, run: dun dund pair %s   (until %s)\n"+
			"Check that the key matches what `dun dund status` prints there.",
			c.Name, c.Fingerprint, c.Code, c.Name, c.Code, c.Expires.Local().Format("15:04:05"))
	case "linked":
		return fmt.Sprintf("linked with %s (key %s)", c.Name, c.Fingerprint)
	}
	return "connect failed: " + c.Error
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func seen(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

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
			fmt.Fprintln(out, FormatConnect(*st.Connect))
			if !ConnectDone(st) {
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
			fmt.Fprintln(out, FormatPeers(st))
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
				fmt.Fprintf(out, "dund: running (pid %d), %s\n", pid, l.socket())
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
				fmt.Fprintln(out, FormatPeers(st))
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
				fmt.Fprintln(out, FormatPeers(st)+"\n(dund is not running: every peer is offline)")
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

func connectCmd(l *loader) *cobra.Command {
	return &cobra.Command{
		Use:   "connect <host:port>",
		Short: "link to another dund's web listener, pairing first: shows a code to type there",
		Long: "Dials ws://<host:port>/peer, the other dund's web listener (`dun dund enable web`\n" +
			"there; a tunnel such as ssh -L is fine, one way is enough). Not paired yet: it\n" +
			"shows a code and the other dund's key; on that host run `dun dund pair <code>`\n" +
			"within 5 minutes. Paired: the link stays up, and this dund redials it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return peerAsk(l, cmd.OutOrStdout(), proto.DundPeer{Op: "connect", Arg: args[0]}, nil)
		},
	}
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
