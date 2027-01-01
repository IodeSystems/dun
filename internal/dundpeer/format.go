package dundpeer

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/iodesystems/dun/proto"
)

// The peer state as text, for every place that shows it: `dun dund peers`
// and the rest of the CLI (internal/dundcli peercmd.go), the TUI's /dund,
// and dund's own /dund for any client (internal/dund commands.go).

// SlashUsage is /dund's words, the TUI's and dund's.
const SlashUsage = "[peers | connect <host:port | hub/peer> [--fp <fingerprint>] | pair <code> | unpair <name> | name <name> | address [add|remove <url>]]"

// ParseSlash is /dund's words as the peer op they ask for; false: not
// words it takes (bare is peers; connect, pair, unpair and name need one).
func ParseSlash(args []string) (proto.DundPeer, bool) {
	op := proto.DundPeer{Op: "peers"}
	if len(args) > 0 {
		op.Op = strings.ToLower(args[0])
		op.Arg = strings.Join(args[1:], " ")
	}
	switch op.Op {
	case "peers", "status", "address":
		return op, true
	case "connect", "pair", "unpair", "name":
		return op, strings.TrimSpace(op.Arg) != ""
	}
	return op, false
}

// ConnectDone: a connect's reply that ends it.
func ConnectDone(st proto.DundPeers) bool { return st.Connect == nil || st.Connect.State != "waiting" }

// FormatPeers is DundPeers for a person: this dund, its peers, the
// pairings that wait here, and why config edits are read on a timer.
func FormatPeers(st proto.DundPeers) string {
	var b strings.Builder
	key := st.Fingerprint
	if key == "" {
		key = "(made at dund's first start)"
	}
	fmt.Fprintf(&b, "this dund: %s  key %s", st.Name, key)
	if st.Build != "" {
		fmt.Fprintf(&b, "  build %s", st.Build)
	}
	b.WriteString("\n")
	if len(st.Candidates) == 0 {
		b.WriteString("reachable at: nowhere announced (it dials out only; dun dund enable web on a non-loopback address, or dun dund address add <url>)\n")
	} else {
		b.WriteString("reachable at:\n")
		for _, c := range st.Candidates {
			b.WriteString("  " + FormatCandidate(c) + "\n")
		}
	}
	if len(st.Peers) == 0 {
		b.WriteString("no peers: pair one with dun dund connect <host:port> (or /dund connect)\n")
	} else {
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PEER\tKEY\tSTATE\tPATH\tBUILD\tADDRESS\tLAST SEEN")
		var why []string
		for _, p := range st.Peers {
			name := p.Name
			if p.Claims != "" {
				name += " (calls itself " + p.Claims + ")"
			}
			state := p.State
			if p.State == StateNeedsUpgrade {
				switch p.Older {
				case "this":
					state += " (this dund)"
				case "peer":
					state += " (" + p.Name + ")"
				}
			}
			if p.Error != "" && p.State == StateOffline {
				why = append(why, "  "+p.Name+": "+p.Error)
			}
			addr := p.Addr
			if addr != "" && !p.Dial {
				addr = "from " + addr
			}
			build := p.Build
			switch p.Older {
			case "peer":
				build += " (older)"
			case "this":
				build += " (newer than this dund's)"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, p.Fingerprint, state, orDash(p.Path), orDash(strings.TrimSpace(build)), orDash(addr), seen(p.LastSeen))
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
	if st.ConfigWatch != "" {
		b.WriteString("config edits: " + st.ConfigWatch + "\n")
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

// FormatCandidate is one candidate as a line.
func FormatCandidate(c proto.DundPeerCandidate) string {
	s := c.Kind + " " + c.Addr
	if c.Via != "" {
		s = c.Kind + " via " + c.Via
	}
	if !c.Dialable {
		s += " (not dialable from outside)"
	}
	return strings.TrimSpace(s)
}

// WireCandidates is cs as proto has them (a hub's key as its fingerprint).
func WireCandidates(cs []Candidate) []proto.DundPeerCandidate {
	var out []proto.DundPeerCandidate
	for _, c := range cs {
		w := proto.DundPeerCandidate{Kind: c.Kind, Addr: c.Addr, Dialable: c.Dialable}
		if pub := (Peer{Key: c.Via}).PubKey(); pub != nil {
			w.Via = Fingerprint(pub)
		}
		out = append(out, w)
	}
	return out
}
