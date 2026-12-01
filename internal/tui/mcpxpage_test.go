package tui

import (
	"strings"
	"testing"
)

// /mcpx goes to the engine as typed, quotes kept; its answer opens in the
// pager of the client that asked, tabs expanded. One nobody here asked for
// is a reply line.
func TestMCPX_PagerInTheAskingClient(t *testing.T) {
	v := newVtui(100, 30)
	rec := &recWC{}
	v.m.proc = &dunProc{stdin: rec}
	v.m.slashLine = `/mcpx dun read --grep="a  b" --path=./`
	engineSlash("mcpx")(&v.m, strings.Fields(v.m.slashLine)[1:])
	if got := rec.String(); !strings.Contains(got, `"action":"mcpx dun read --grep=\"a  b\" --path=./"`) {
		t.Errorf("sent: %s", got)
	}
	v.event(map[string]any{"type": "control", "id": "mcpx", "action": "dun read --path=./", "message": "head\n[ok]\n1\tpackage a"})
	pv, _ := v.m.pg.id.(*mcpxPage)
	if !v.m.paging || pv == nil || pv.doc.title != "/mcpx dun read --path=./" || !strings.Contains(pv.doc.nodes[0].body, "1    package a") {
		t.Fatalf("pager: paging=%v %+v", v.m.paging, pv)
	}
	v.m.paging = false
	v.event(map[string]any{"type": "control", "id": "mcpx", "action": "dun read", "message": "from another client"})
	if v.m.paging {
		t.Error("an answer this client did not ask for opened the pager")
	}
	if !strings.Contains(v.view(), "from another client") {
		t.Errorf("not shown as a reply:\n%s", v.view())
	}
}
