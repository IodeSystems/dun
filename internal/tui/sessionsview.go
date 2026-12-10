package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /sessions in the TUI: a screen (panes.go) of the sessions dund runs, every
// workspace: each one's clients, what its engine does, the editor prompts
// waiting and its last event, with SPINNING where an editor waits on a turn
// dun does not run (proto.SessionSummary.Spinning). `dun sessions` shows the
// same columns. Read-only; refreshed every sessionsEvery while open, as /ps
// (psscreen.go): a reading or tick for a closed screen (or an earlier
// opening: gen) ends the chain.
//
// Listed: the sessions with an engine or a client attached. The others
// (stopped, saved) are counted in the status pane: /resume and
// `dun sessions --all` list them.

const sessionsEvery = 2 * time.Second

type (
	sessionsMsg struct {
		gen  int
		list []proto.SessionSummary
		// tails are the end of each session listed, by id: its last
		// request, when the model last answered and the last file edited,
		// read from the transcript off the UI goroutine.
		tails map[string]harness.SessionTail
		err   error
	}
	sessionsTickMsg struct{ gen int }
)

type sessionsView struct {
	gen   int
	list  func() ([]proto.SessionSummary, error)
	self  string
	items []proto.SessionSummary // the live ones
	tails map[string]harness.SessionTail
	other int // listed by dund, not live: not shown
	have  bool
	err   error
	at    time.Time // when the reading was taken: ages are measured at it
	width int
	doc   pageDoc
	ids   []string // the node's session, parallel to doc.nodes
}

func (v *sessionsView) page() pageDoc { return v.doc }

func (v *sessionsView) setWidth(w int) {
	if w != v.width {
		v.width = w
		v.build()
	}
}

// The live table's layout is sesslist's (sesslist.LiveText), shared with
// dund's /sessions: one table for the screen and the text.
var (
	sessionLive    = sesslist.IsLive
	sessionsHeader = sesslist.LiveHeader
	sessionsRow    = sesslist.LiveRow
)

func (v *sessionsView) build() {
	v.ids = v.ids[:0]
	if !v.have {
		text := "Asking dund for its sessions…"
		if v.err != nil {
			text = "Cannot list the sessions: " + v.err.Error()
		}
		v.doc = pageDoc{title: "/sessions", nodes: []pageNode{{body: text}}}
		v.ids = append(v.ids, "")
		return
	}
	doc := pageDoc{title: "/sessions", header: stSecondary.Render(sessionsHeader())}
	for _, s := range v.items {
		n := pageNode{head: sessionsRow(s, v.at), pre: true, err: s.Spinning(v.at)}
		if s.ID == v.self {
			n.head = strings.Replace(n.head, s.ID, s.ID+"•", 1) // this TUI's own
		}
		body := sesslist.LiveDetail(s, v.tails[s.ID], v.at, v.width)
		n.body = strings.Join(body, "\n")
		n.rows = func(int) []string { return body }
		doc.nodes = append(doc.nodes, n)
		v.ids = append(v.ids, s.ID)
	}
	if len(doc.nodes) == 0 {
		doc.nodes = []pageNode{{body: "No session has an engine or a client now."}}
		v.ids = append(v.ids, "")
	}
	v.doc = doc
}

func (v *sessionsView) lines(_ *tuiModel, w int) []string {
	s := stHeader.Render("/sessions")
	if v.have {
		spin := 0
		for _, it := range v.items {
			if it.Spinning(v.at) {
				spin++
			}
		}
		s += StDim.Render(" · ") + textfmt.Plural(len(v.items), "live session")
		if spin > 0 {
			s += StDim.Render(" · ") + StErr.Render(fmt.Sprintf("%d spinning", spin))
		}
		if v.other > 0 {
			s += StDim.Render(" · ") + fmt.Sprintf("%d stopped (/resume)", v.other)
		}
	}
	if v.err != nil && v.have {
		s += StDim.Render(" · ") + StErr.Render("listing failed: "+v.err.Error())
	}
	return wrapToRows(s, w)
}

func (v *sessionsView) hint() string { return "↑↓ move" + StDim.Render(" · esc back") }

// sessionsSlash opens /sessions; dund's list comes in a command.
func sessionsSlash(m *tuiModel, _ []string) tea.Cmd {
	list := m.sessionsList
	if list == nil {
		list = dundSessions
	}
	m.sessionsGen++
	v := &sessionsView{gen: m.sessionsGen, list: list, self: m.sessionID, width: m.vp.Width}
	v.build()
	m.pg = newPager(-1, v)
	m.paging = true
	m.scr = sessionsScreen()
	m.syncPager()
	return sessionsRead(v)
}

func (m *tuiModel) sessionsPaging() *sessionsView {
	if !m.paging {
		return nil
	}
	v, _ := m.pg.id.(*sessionsView)
	return v
}

// sessionsRead asks dund off the UI goroutine, and reads the end of each
// live session's transcript.
func sessionsRead(v *sessionsView) tea.Cmd {
	gen, list := v.gen, v.list
	return func() tea.Msg {
		l, err := list()
		tails := map[string]harness.SessionTail{}
		for _, s := range l {
			if sessionLive(s) {
				tails[s.ID] = sesslist.LiveTail(s)
			}
		}
		return sessionsMsg{gen: gen, list: l, tails: tails, err: err}
	}
}

// noteSessions takes a reading into the open screen and schedules the next.
func (m tuiModel) noteSessions(msg sessionsMsg) (tuiModel, tea.Cmd) {
	v := m.sessionsPaging()
	if v == nil || v.gen != msg.gen {
		return m, nil
	}
	if msg.err != nil {
		v.err = msg.err // the last good reading stays
	} else {
		v.items, v.other = nil, 0
		for _, s := range msg.list {
			if sessionLive(s) {
				v.items = append(v.items, s)
			} else {
				v.other++
			}
		}
		v.tails, v.have, v.err, v.at = msg.tails, true, nil, time.Now()
	}
	// The selection stays on its session, not its row.
	var sel string
	if m.pg.cur >= 0 && m.pg.cur < len(v.ids) {
		sel = v.ids[m.pg.cur]
	}
	v.build()
	m.pg.open = map[int]bool{}
	for i, n := range v.doc.nodes {
		if n.body != "" {
			m.pg.open[i] = true
		}
		if sel != "" && v.ids[i] == sel {
			m.pg.cur = i
		}
	}
	m.syncPager()
	gen := v.gen
	return m, tea.Tick(sessionsEvery, func(time.Time) tea.Msg { return sessionsTickMsg{gen: gen} })
}

func (m tuiModel) noteSessionsTick(msg sessionsTickMsg) (tuiModel, tea.Cmd) {
	if v := m.sessionsPaging(); v != nil && v.gen == msg.gen {
		return m, sessionsRead(v)
	}
	return m, nil
}

func sessionsScreen() *paneScreen {
	return &paneScreen{
		panes: []screenPane{{body: viewStatusPane{}, fixed: true}, {name: "sessions", body: sessionsListPane{}, weight: 3, min: 4}},
		focus: 1,
		valid: func(m *tuiModel) bool { return m.sessionsPaging() != nil },
	}
}

type sessionsListPane struct{}

func (sessionsListPane) view(m *tuiModel, w, h int) string { return m.pg.view(w, h) }

func (sessionsListPane) key(m *tuiModel, msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "enter", "space", "right", "l", "left", "h":
		return true // the rows are open already
	}
	return m.pg.key(msg.String())
}

func (sessionsListPane) hint(m *tuiModel) string {
	if v := m.sessionsPaging(); v != nil {
		return v.hint()
	}
	return ""
}
