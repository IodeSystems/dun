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
const SlashUsage = "[peers | connect <host:port> | pair <code> | unpair <name> | name <name>]"

// ParseSlash is /dund's words as the peer op they ask for; false: not
// words it takes (bare is peers; connect, pair, unpair and name need one).
func ParseSlash(args []string) (proto.DundPeer, bool) {
	op := proto.DundPeer{Op: "peers"}
	if len(args) > 0 {
		op.Op = strings.ToLower(args[0])
		op.Arg = strings.Join(args[1:], " ")
	}
	switch op.Op {
	case "peers", "status":
		return op, true
	case "connect", "pair", "unpair", "name":
		return op, strings.TrimSpace(op.Arg) != ""
	}
	return op, false
}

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
			if p.Error != "" && p.State == StateOffline {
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
