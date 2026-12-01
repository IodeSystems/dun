package main

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/internal/ragtable"
	"github.com/iodesystems/dun/proto"
)

// /rag projects: dund's project sets as one table, and the few settings that
// can change (docs/rag.md, "/rag projects"). The engine does it for every
// client: the TUI asks for the structured view (control "ragprojects",
// action "view [op]"), every other client for text (action "[op]").
//
//	pin|unpin <project>                       the user file's rag.pinned
//	index <project>                           a rag_index of its directory, now
//	keep <days|unset> [--global|--project <project>]   rag.session_keep_days
//
// A project's directory is known when a pinned entry, a running session or
// this workspace names it; for another the engine cannot pin or index.

// ragSocket is dund's socket; a variable for tests.
var ragSocket = func() string { return dundcli.Socket(harness.DunHome()) }

// ragLinkFor is the link rag_index goes through; a variable for tests.
var ragLinkFor = func() harness.RagLink { return harness.DundRag(ragSocket()) }

// ragProjectsReply runs the operation in action (none: just the report) and
// answers: the structured event for "view", the text otherwise.
func ragProjectsReply(ctx context.Context, ws, action string) any {
	f := strings.Fields(action)
	view := len(f) > 0 && f[0] == "view"
	if view {
		f = f[1:]
	}
	msg := ragProjectsOp(ctx, ws, f)
	rep := ragProjectsReport(ws)
	rep.Message = msg
	if view {
		return rep
	}
	text := ragtable.Text(rep)
	if msg != "" {
		text = msg + "\n\n" + text
	}
	return &proto.ControlEvent{ID: "ragprojects", Action: action, Message: text}
}

func ragProjectsOp(ctx context.Context, ws string, f []string) string {
	if len(f) == 0 {
		return ""
	}
	usage := "usage: /rag projects pin|unpin|index <project> · keep <days|unset> [--global|--project <project>]"
	rep := ragProjectsReport(ws)
	find := func(name string) *proto.RagProjectRow {
		for i := range rep.Rows {
			r := &rep.Rows[i]
			if strings.EqualFold(r.Project, name) || (r.Root != "" && r.Root == fsutil.Canon(name)) {
				return r
			}
		}
		return nil
	}
	needRoot := func(name string) (*proto.RagProjectRow, string) {
		r := find(name)
		switch {
		case r == nil:
			return nil, "no project " + name + " (names are in the table)"
		case r.Root == "":
			return nil, r.Project + ": no directory is known for it — pin or index it from a dun session started in that directory"
		}
		return r, ""
	}
	switch f[0] {
	case "pin", "unpin":
		if len(f) != 2 {
			return usage
		}
		r, why := needRoot(f[1])
		if r == nil {
			return why
		}
		return pinOp(f[0] == "pin", *r, rep.EveryMin)
	case "index":
		if len(f) != 2 {
			return usage
		}
		r, why := needRoot(f[1])
		if r == nil {
			return why
		}
		ictx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		got, err := ragLinkFor().Index(ictx, proto.RagIndex{Project: r.Project, Root: r.Root})
		if err != nil {
			return "index " + r.Project + ": " + err.Error()
		}
		return numfmt.Commaf("indexing %s: %d files queued, %d removed, %d already current — search sees them as the jobs finish",
			r.Project, got.Queued, got.Removed, got.Current)
	case "keep":
		return keepOp(ws, f[1:], find, usage)
	}
	return usage
}

func pinOp(pin bool, r proto.RagProjectRow, every int) string {
	was := false
	path, err := mcpserver.EditUserRag(func(c *mcpserver.RagConfig) {
		var kept []string
		for _, p := range c.Pinned {
			if fsutil.Canon(p) == r.Root || harness.ProjectSlug(p) == r.Project {
				was = true
				continue
			}
			kept = append(kept, p)
		}
		if pin {
			kept = append(kept, r.Root)
		}
		c.Pinned = kept
	})
	if err != nil {
		return "pin " + r.Project + ": " + err.Error()
	}
	switch {
	case pin && was:
		return r.Project + " was already pinned"
	case pin:
		return numfmt.Commaf("pinned %s: dund indexes it at its start and every %d min (while no other index job waits), for every session; saved in %s", r.Project, every, path)
	case !was:
		return r.Project + " was not pinned"
	}
	return "unpinned " + r.Project + ": dund no longer indexes it on a schedule; its index stays on disk and sessions in it still index it; saved in " + path
}

func keepOp(ws string, f []string, find func(string) *proto.RagProjectRow, usage string) string {
	if len(f) == 0 {
		return usage
	}
	days := 0
	if f[0] != "unset" {
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 1 || n > 3650 {
			return "keep: days is 1 to 3650, or unset"
		}
		days = n
	}
	scope, dir := "global", ""
	switch rest := f[1:]; {
	case len(rest) == 0 || len(rest) == 1 && rest[0] == "--global":
	case len(rest) == 2 && rest[0] == "--project":
		r := find(rest[1])
		if r == nil || r.Root == "" {
			return "keep: no directory is known for " + rest[1]
		}
		scope, dir = "project", r.Root
	default:
		return usage
	}
	set := func(c *mcpserver.RagConfig) { c.SessionKeepDays = days }
	var path string
	var err error
	if scope == "global" {
		path, err = mcpserver.EditUserRag(set)
	} else {
		path, err = mcpserver.EditLocalRag(dir, set)
	}
	if err != nil {
		return "keep: " + err.Error()
	}
	who := "every project"
	if scope == "project" {
		who = "that project"
	}
	if days == 0 {
		return fmt.Sprintf("keep unset for %s: closed sessions' history goes back to %d days, pruned at the next dun start; saved in %s", who, mcpserver.SessionKeepDefault, path)
	}
	return numfmt.Commaf("closed sessions' history is kept %d days for %s, then pruned at the next dun start in it; saved in %s", days, who, path)
}

// ragProjectsReport is dund's project sets and the settings, as of now.
func ragProjectsReport(ws string) *proto.RagProjects {
	g := mcpserver.LoadRagGlobal()
	if g == nil {
		g = &mcpserver.RagConfig{}
	}
	rep := &proto.RagProjects{Rows: []proto.RagProjectRow{}, Current: harness.ProjectSlug(ws),
		MaxOpen: orDefault(g.MaxOpen, 4), IdleMin: orDefault(g.IdleCloseMin, 10), BudgetPct: orDefault(g.RSSBudgetPct, 25),
		EveryMin: orDefault(g.AutoloadEveryMin, 60), AutoMaxMB: orDefault(g.AutoloadMaxMB, 1024),
		CapsFile: mcpserver.UserServersFile(), KeepGlobal: g.SessionKeepDays, Keep: mcpserver.SessionKeepDays(ws),
		Sources: []string{"code on", "docs on", "sessions on", "memory on (DUN_MEMORY=0 turns it off)"},
		Boosts:  []string{harness.BoostSummary()}}
	rep.StagesFile = dunconfig.ConfigPath()
	if rep.Keep != orDefault(g.SessionKeepDays, mcpserver.SessionKeepDefault) {
		rep.KeepProject = rep.Keep
	}

	roots := map[string]string{} // project → directory
	pinned := map[string]bool{}
	for _, p := range g.Pinned {
		root := fsutil.Canon(p)
		roots[harness.ProjectSlug(root)] = root
		pinned[harness.ProjectSlug(root)] = true
	}
	var list *proto.ProcsList
	var err error
	if list, err = dundcli.FetchProcs(ragSocket()); err == nil && (list.Rag == nil || list.Rag.Sets == nil) {
		err = fmt.Errorf("this dund has no project sets (an older build)")
	}
	at := map[string]int{}
	add := func(name string) *proto.RagProjectRow {
		if i, ok := at[name]; ok {
			return &rep.Rows[i]
		}
		rep.Rows = append(rep.Rows, proto.RagProjectRow{Project: name, State: "closed", Files: -1})
		at[name] = len(rep.Rows) - 1
		return &rep.Rows[len(rep.Rows)-1]
	}
	if err != nil {
		rep.Down, rep.Note = true, "dund did not answer ("+err.Error()+"): start it with `dun dund service restart`"
	} else {
		s := list.Rag.Sets
		rep.Stages = list.Rag.Stages
		rep.Open, rep.MaxOpen, rep.IdleMin, rep.BudgetPct = s.Open, s.Max, s.IdleCloseMin, s.BudgetPct
		rep.RSSMB, rep.BudgetMB = s.RSSMB, s.BudgetMB
		for _, se := range list.Sessions {
			if se.Project != "" && se.Workspace != "" && roots[se.Project] == "" {
				roots[se.Project] = fsutil.Canon(se.Workspace)
			}
		}
		if roots[rep.Current] == "" {
			roots[rep.Current] = fsutil.Canon(ws)
		}
		for _, p := range s.Projects {
			r := add(p.Project)
			r.State, r.Files, r.Bytes = p.State, p.Files, p.Bytes
			if !p.LastIndex.IsZero() {
				r.LastIndex = p.LastIndex.Unix()
			}
		}
	}
	if roots[rep.Current] == "" {
		roots[rep.Current] = fsutil.Canon(ws)
	}
	add(rep.Current) // the project this session is in, indexed or not
	for p := range pinned {
		add(p)
	}
	if len(rep.Stages) == 0 { // dund down or older: what a dund started now would run
		rep.Stages = ragd.Stages(dunconfig.LoadConfig(), tesseractOn())
	}
	for i := range rep.Rows {
		r := &rep.Rows[i]
		r.Root, r.Pinned = roots[r.Project], pinned[r.Project]
	}
	rank := func(r proto.RagProjectRow) int {
		switch {
		case r.Project == rep.Current:
			return 0
		case r.State != "closed":
			return 1
		}
		return 2
	}
	sort.SliceStable(rep.Rows, func(i, j int) bool {
		a, b := rep.Rows[i], rep.Rows[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		return a.Project < b.Project
	})
	return rep
}

func orDefault(n, d int) int {
	if n > 0 {
		return n
	}
	return d
}

// tesseractOn says tesseract is installed (a variable for tests).
var tesseractOn = func() bool { _, err := exec.LookPath("tesseract"); return err == nil }
