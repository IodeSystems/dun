package tui

import "strings"

// /mcpx's answer (cmd/dun mcpxslash.go): a tool's result, opened in the
// pager of the client that asked. Another client shows it as a reply.

type mcpxPage struct{ doc pageDoc }

func (v *mcpxPage) page() pageDoc { return v.doc }

// openMCPXPage opens the answer to /mcpx action in the pager.
func (m *tuiModel) openMCPXPage(action, msg string) {
	title := strings.TrimSpace("/mcpx " + action)
	m.pg = newPager(-1, &mcpxPage{doc: pageDoc{title: title, nodes: []pageNode{{body: detab(stripANSI(msg))}}}})
	m.paging = true
	m.syncPager()
}
