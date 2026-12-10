package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/proto"
)

// /dund: this dund's peers, and connect, pair, unpair and name, as `dun dund
// …` does them (dundcli peercmd.go; docs/multi-host.md).

// dundPeerMsg is one answer from dund: text to show, and, while a connect
// waits for its code to be typed, the read of the next.
type dundPeerMsg struct {
	text string
	err  bool
	next tea.Cmd
}

const dundUsage = "usage: /dund " + dundpeer.SlashUsage

func dundSlash(_ *tuiModel, args []string) tea.Cmd {
	op, ok := dundpeer.ParseSlash(args)
	if !ok {
		return func() tea.Msg { return dundPeerMsg{text: dundUsage, err: true} }
	}
	return dundPeerAsk(op)
}

// dundPeerAsk asks dund off the UI goroutine; each answer comes back as a
// dundPeerMsg, in order.
func dundPeerAsk(op proto.DundPeer) tea.Cmd {
	ch := make(chan dundPeerMsg, 4)
	go func() {
		defer close(ch)
		wait := 15 * time.Second
		if op.Op == "connect" {
			wait = dundpeer.CodeTTL + 2*time.Minute
		}
		err := dundcli.PeerCall(dundcli.Socket(dunconfig.DunHome()), op, wait, func(st proto.DundPeers) bool {
			var text string
			switch {
			case st.Connect != nil:
				text = dundpeer.FormatConnect(*st.Connect)
			case st.Said != "":
				text = st.Said
			default:
				text = dundpeer.FormatPeers(st)
			}
			ch <- dundPeerMsg{text: text, err: st.Connect != nil && st.Connect.State == "failed"}
			return !dundpeer.ConnectDone(st)
		})
		if dundcli.IsNoDund(err) {
			ch <- dundPeerMsg{text: "dund is not running", err: true}
		} else if err != nil {
			ch <- dundPeerMsg{text: "/dund " + op.Op + ": " + err.Error(), err: true}
		}
	}()
	var next tea.Cmd
	next = func() tea.Msg {
		m, ok := <-ch
		if !ok {
			return nil
		}
		m.next = next
		return m
	}
	return next
}
