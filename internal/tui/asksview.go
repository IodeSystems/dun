package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// /asks: the asks that wait on the person, answered from the terminal as
// the desk answers them (dund's plan_answer, the person's own client).
// An approval of a document is of the text /asks show printed: its hash
// goes with the answer (proto.PlanAnswer.DocHash), and dund refuses it
// when the ask's text changed since (docs/notes/improve-process.md "What
// is trusted"). A document not shown here is not approved from here.

const asksUsage = "/asks [show <id> | approve <id> [note] | reject <id> [note]]: the asks waiting on you; approve a document after /asks show prints it"

// The calls to dund (tests set them).
var (
	asksList   = func() (proto.PlanListing, error) { return dundcli.PlanList(dundcli.Socket(dunconfig.DunHome())) }
	asksAnswer = func(p proto.PlanAnswer) (proto.PlanAnswered, error) {
		return dundcli.PlanAnswer(dundcli.Socket(dunconfig.DunHome()), p)
	}
)

// asksMsg is dund's answer to /asks: text to show; shown, the ask whose
// document it printed, and that text's hash.
type asksMsg struct {
	text      string
	err       bool
	shown, at string
}

func asksSlash(m *tuiModel, args []string) tea.Cmd {
	op, id := "", ""
	if len(args) > 0 {
		op = args[0]
	}
	if len(args) > 1 {
		id = strings.TrimPrefix(args[1], "ask:")
	}
	note := ""
	if len(args) > 2 {
		note = strings.Join(args[2:], " ")
	}
	switch {
	case op == "":
		return asksDo(func() asksMsg { return asksListed() })
	case (op == "show" || op == "approve" || op == "reject") && id != "":
	default:
		return func() tea.Msg { return asksMsg{text: asksUsage, err: true} }
	}
	shown := ""
	if m != nil {
		shown = m.asksShown[id]
	}
	return asksDo(func() asksMsg {
		a, err := askNamed(id)
		if err != nil {
			return asksMsg{text: "/asks " + op + ": " + err.Error(), err: true}
		}
		switch op {
		case "show":
			return asksMsg{text: askText(a), shown: a.ID, at: docHashOf(a)}
		case "reject":
			return asksSent(proto.PlanAnswer{ID: a.ID, Reject: true, Note: note})
		}
		yes := true
		p := proto.PlanAnswer{ID: a.ID, Approve: &yes, Note: note, Version: a.Version}
		if a.Kind == proto.AskApprove && a.Doc != "" {
			if shown == "" {
				return asksMsg{text: "/asks approve: ask:" + a.ID + " is a document: read it first (/asks show " + a.ID + "), then approve what you read", err: true}
			}
			p.DocHash = shown
		}
		return asksSent(p)
	})
}

func asksDo(f func() asksMsg) tea.Cmd { return func() tea.Msg { return f() } }

// asksListed is the asks waiting on the person, one line each.
func asksListed() asksMsg {
	l, err := asksList()
	if err != nil {
		return asksErr(err)
	}
	var lines []string
	for _, a := range l.Asks {
		if a.To != "" {
			continue // a session's, owner first
		}
		lines = append(lines, fmt.Sprintf("ask:%s · %s · %s", a.ID, a.Kind, oneLineOf(a.Question)))
	}
	if len(lines) == 0 {
		return asksMsg{text: "nothing waits on you"}
	}
	return asksMsg{text: strings.Join(lines, "\n")}
}

// askNamed is the ask id waiting on the person.
func askNamed(id string) (proto.StepAsk, error) {
	l, err := asksList()
	if err != nil {
		return proto.StepAsk{}, err
	}
	for _, a := range l.Asks {
		if a.ID == id && a.To == "" {
			return a, nil
		}
	}
	return proto.StepAsk{}, fmt.Errorf("no ask:%s waits on you", id)
}

// askText is ask a as /asks show prints it: its question, then its
// document's text as dund has it, word for word.
func askText(a proto.StepAsk) string {
	s := "ask:" + a.ID + " · " + a.Kind + ": " + oneLineOf(a.Question)
	if a.Doc != "" {
		s += "\n" + a.Doc + ":\n" + a.DocText
	}
	return s
}

// docHashOf is the hash of a's document as shown ("" none).
func docHashOf(a proto.StepAsk) string {
	if a.Kind != proto.AskApprove || a.Doc == "" {
		return ""
	}
	return plansvc.DocHash(a.DocText)
}

func asksSent(p proto.PlanAnswer) asksMsg {
	got, err := asksAnswer(p)
	if err != nil {
		return asksErr(err)
	}
	return asksMsg{text: got.Sent}
}

func asksErr(err error) asksMsg {
	if dundcli.IsNoDund(err) {
		return asksMsg{text: "dund is not running", err: true}
	}
	return asksMsg{text: "/asks: " + err.Error(), err: true}
}
