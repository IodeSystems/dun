package acpgw

// How subprojects start and finish (docs/dun-acp.md "Projects (as built)";
// Carl 2026-12-11: "rebase on main as a teardown and deal with conflicts,
// but ask me a question for a clarification").
//
// A project says it in its own AGENTS.md (or CLAUDE.md, when it has no
// AGENTS.md section), which the agents working there read anyway:
//
//	## Subprojects
//
//	### Startup
//	Make a git worktree on branch goal/{slug} in this folder ...
//
//	### Teardown
//	Rebase on main; if there are conflicts, ask me ...
//
// The section describes the project's subprojects: a new one's startup is
// found from its parent folder up, a subproject's teardown from its parent
// up, to the top project; the nearest section that has it wins, so a
// subproject that is itself a parent overrides for its own subtree.
// {slug}, {path}, {parent} and {title} in the text are filled in.
//
//   - New subproject: its folder, then a session there whose first message
//     is the startup instructions (one block, marked, shown collapsed) and
//     the person's prompt (its own block). The instructions own git; with
//     none anywhere up, the gateway can make the worktree itself.
//   - Done: with a teardown, the subproject is "finishing" and the teardown
//     goes as a prompt to its session (its last one the gateway holds, else
//     a new one in its folder). The agent reports with dun_project_status:
//     done ends it; open puts it back, with the reason; blocked says it
//     waits on the person. A turn that ends with no report marks the
//     teardown stalled (Retry, Mark done anyway, Reopen in the desk). With
//     no teardown, Done is done.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// metaInstructions marks a prompt block that is a project's startup or
	// teardown instructions: {kind, from (the project's title), file}. The
	// desk shows it collapsed.
	metaInstructions = "dunacp/instructions"
	sectionStartup   = "startup"
	sectionTeardown  = "teardown"
)

// instructionFiles are read in each folder, in order; the first with the
// section answers for that folder.
var instructionFiles = []string{"AGENTS.md", "CLAUDE.md"}

var headingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

// subprojectSection is text's "Subprojects" heading's "Startup" or
// "Teardown" subsection (which), trimmed; "" when there is none. Headings in
// fenced code do not count.
func subprojectSection(text, which string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	fence := false
	secLevel, subLevel := 0, 0
	var out []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
		}
		var level int
		var name string
		if m := headingRE.FindStringSubmatch(l); m != nil && !fence {
			level, name = len(m[1]), strings.ToLower(strings.TrimSpace(m[2]))
		}
		if level > 0 {
			if subLevel > 0 && level <= subLevel {
				break // the subsection ends
			}
			if secLevel > 0 && level <= secLevel {
				secLevel = 0 // the section ends with no such subsection
			}
			if secLevel == 0 && subLevel == 0 && (name == "subprojects" || name == "sub-projects") {
				secLevel = level
				continue
			}
			if secLevel > 0 && subLevel == 0 && level > secLevel && name == which {
				subLevel = level
				continue
			}
		}
		if subLevel > 0 {
			out = append(out, l)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// effectiveSection is which's text in effect from folder dir up to top (both
// included), and the file it is in; "" and "" when none has it.
func effectiveSection(dir, top, which string) (string, string) {
	return nearestText(dir, top, func(d string) (string, string) {
		return sectionIn(d, func(text string) string { return subprojectSection(text, which) })
	})
}

// nearestText walks from folder dir up to top (both included) and answers
// the first folder's text that find gives, with its file; "" and "" when
// none has it. The lookup the subprojects' instructions and the session
// review's (review.go) share: the nearest folder wins.
func nearestText(dir, top string, find func(d string) (text, file string)) (string, string) {
	for d := filepath.Clean(dir); within(top, d); d = filepath.Dir(d) {
		if t, f := find(d); t != "" {
			return t, f
		}
		if d == top || filepath.Dir(d) == d {
			break
		}
	}
	return "", ""
}

// sectionIn is the first of folder d's instructionFiles in which section
// finds text, and that file.
func sectionIn(d string, section func(text string) string) (string, string) {
	for _, name := range instructionFiles {
		p := filepath.Join(d, name)
		b, err := readHead(p, 1<<20)
		if err != nil {
			continue
		}
		if t := section(string(b)); t != "" {
			return t, p
		}
	}
	return "", ""
}

// projectInstructions is GET /projects/instructions' answer and
// dun_project_instructions': what a folder's new subprojects start with,
// and how the folder itself (a subproject) finishes.
type projectInstructions struct {
	Path         string `json:"path"`
	Project      string `json:"project"` // the project holding it
	Startup      string `json:"startup,omitempty"`
	StartupFrom  string `json:"startupFrom,omitempty"`
	Teardown     string `json:"teardown,omitempty"`
	TeardownFrom string `json:"teardownFrom,omitempty"`
}

func (h *projectHub) instructions(path string) (projectInstructions, error) {
	f := h.load()
	owner, top := f.owner(path), f.rootOf(path)
	if owner == nil {
		return projectInstructions{}, fmt.Errorf("%s: %w (no project holds it)", path, errNotProject)
	}
	in := projectInstructions{Path: path, Project: owner.Path}
	in.Startup, in.StartupFrom = effectiveSection(path, top.Path, sectionStartup)
	if path != top.Path {
		in.Teardown, in.TeardownFrom = effectiveSection(filepath.Dir(path), top.Path, sectionTeardown)
	}
	return in, nil
}

// fillProject puts a subproject's names into instructions' text.
func fillProject(text string, e *projectEntry) string {
	slug := filepath.Base(e.Path)
	return strings.NewReplacer("{slug}", slug, "{name}", slug, "{path}", e.Path, "{parent}", filepath.Dir(e.Path), "{title}", e.Title).Replace(text)
}

// instrPromptBlock is instructions as a prompt block: a header for the
// model, the text, and the mark the desk shows it collapsed by.
func instrPromptBlock(kind, fromTitle, file, header, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "text", "text": header + "\n\n" + text,
		"_meta": map[string]any{metaInstructions: map[string]string{"kind": kind, "from": fromTitle, "file": file}}})
	return b
}

func textBlock(text string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "text", "text": text})
	return b
}

// titleAt is the title of the project at path, else its folder's name.
func (f *projectsFile) titleAt(path string) string {
	if e := f.find(path); e != nil && e.Title != "" {
		return e.Title
	}
	return filepath.Base(path)
}

// ---- creating a subproject

// subprojectReq is POST /projects/new's body and dun_subproject's arguments.
type subprojectReq struct {
	Parent   string `json:"parent"`
	Prompt   string `json:"prompt"`
	Slug     string `json:"slug,omitempty"`
	Agent    string `json:"agent,omitempty"`
	Worktree bool   `json:"worktree,omitempty"` // only with no startup instructions
	Start    *bool  `json:"start,omitempty"`    // default true
	// From is the session that asks for it ("<agent>:<session>"): set by
	// dun_subproject only, never read from the route's body, so the
	// person's own New subproject names no starter and stays a root.
	From string `json:"-"`
}

type subprojectRes struct {
	Path        string `json:"path"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Branch      string `json:"branch,omitempty"`
	Agent       string `json:"agent,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	Session     string `json:"session,omitempty"` // its name in the messages' namespace
	StartupFrom string `json:"startupFrom,omitempty"`
	// Startup is the startup instructions it got, filled in ({slug},
	// {path}…): what a delegated step's owner follows first (dun_subproject
	// for a dun caller, which starts no session).
	Startup string       `json:"startup,omitempty"`
	Node    *ProjectNode `json:"node,omitempty"`
	Warning string       `json:"warning,omitempty"` // made, but its session did not start
}

// slugCheck is GET /projects/slug's answer: the name a prompt gives under
// parent (unique there), or whether a typed one is free; and what the new
// subproject starts with.
type slugCheck struct {
	Slug        string `json:"slug"`
	Valid       bool   `json:"valid"`
	Free        bool   `json:"free"`
	Reason      string `json:"reason,omitempty"`
	Git         bool   `json:"git"`                   // parent is in a checkout
	Startup     string `json:"startup,omitempty"`     // the startup instructions in effect
	StartupFrom string `json:"startupFrom,omitempty"` // their file
}

func (h *projectHub) checkSlug(ctx context.Context, parent, prompt, slug string) (slugCheck, error) {
	f := h.load()
	if f.find(parent) == nil {
		return slugCheck{}, fmt.Errorf("%s: %w (mark it as a project first)", parent, errNotProject)
	}
	c := slugCheck{Git: gitOf(parent) != nil}
	c.Startup, c.StartupFrom = effectiveSection(parent, f.rootOf(parent).Path, sectionStartup)
	free := func(s string) (bool, string) {
		if _, err := os.Lstat(filepath.Join(parent, s)); err == nil {
			return false, "a folder " + s + " is there already"
		}
		if c.Git && branchExists(ctx, parent, goalBranchPref+s) {
			return false, "the branch " + goalBranchPref + s + " exists already"
		}
		return true, ""
	}
	if slug != "" {
		c.Slug, c.Valid = slug, validSlug(slug)
		if !c.Valid {
			c.Reason = "lower-case letters and digits, joined by single '-', '_' or '.'; up to 64"
			return c, nil
		}
		c.Free, c.Reason = free(slug)
		return c, nil
	}
	base := slugOf(prompt)
	c.Slug, c.Valid = base, true
	for i := 2; ; i++ {
		if ok, _ := free(c.Slug); ok || i > 99 {
			c.Free = ok
			break
		}
		c.Slug = fmt.Sprintf("%s-%d", base, i)
	}
	return c, nil
}

// newSubproject makes a subproject under req.Parent (a project) and, unless
// asked not to, starts a session there with the startup instructions and
// the prompt.
func (s *Server) newSubproject(ctx context.Context, req subprojectReq) (subprojectRes, error) {
	h := s.projects
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return subprojectRes{}, errors.New("a prompt is required")
	}
	if len(prompt) > maxGoalPrompt {
		return subprojectRes{}, fmt.Errorf("the prompt is over %d KiB", maxGoalPrompt>>10)
	}
	start := req.Start == nil || *req.Start
	agent := strings.TrimSpace(req.Agent)
	if agent == "" {
		if d, ok := s.defaultEntry(); ok {
			agent = d.ID
		}
	}
	var a *Agent
	if start {
		if a = s.agent(agent); a == nil || a.isGone() {
			if agent == "" {
				return subprojectRes{}, errors.New("no agent on this host to start a session with")
			}
			return subprojectRes{}, fmt.Errorf("no agent %s on this host", agent)
		}
	}
	parent := filepath.Clean(strings.TrimSpace(req.Parent))

	h.cmu.Lock()
	c, err := h.checkSlug(ctx, parent, prompt, strings.TrimSpace(req.Slug))
	if err == nil && !c.Valid {
		err = fmt.Errorf("the name %q: %s", c.Slug, c.Reason)
	} else if err == nil && !c.Free {
		err = fmt.Errorf("the name %q: %s: %w", c.Slug, c.Reason, errExists)
	}
	if err != nil {
		h.cmu.Unlock()
		return subprojectRes{}, err
	}
	path := filepath.Join(parent, c.Slug)
	res := subprojectRes{Path: path, Slug: c.Slug, Title: titleOf(prompt), Agent: agent, StartupFrom: c.StartupFrom}
	// The folder is made empty, so a session can start in it: startup
	// instructions may make it a worktree (git takes an empty folder).
	if err := os.Mkdir(path, 0o755); err != nil {
		h.cmu.Unlock()
		return subprojectRes{}, err
	}
	if req.Worktree && c.Startup == "" {
		if !c.Git {
			_ = os.Remove(path)
			h.cmu.Unlock()
			return subprojectRes{}, fmt.Errorf("%s is not in a git checkout: no worktree to make", parent)
		}
		if res.Branch, err = addWorktree(ctx, parent, path, c.Slug); err != nil {
			_ = os.Remove(path)
			h.cmu.Unlock()
			return subprojectRes{}, err
		}
	}
	e := &projectEntry{Path: path, Title: res.Title, Prompt: prompt, Status: statusActive, Created: time.Now().UTC(), Agent: agent, Branch: res.Branch, StartedBy: req.From}
	if c.Startup != "" {
		res.Startup = fillProject(c.Startup, e)
	}
	parentTitle := ""
	err = h.update(func(f *projectsFile) error {
		parentTitle = f.titleAt(parent)
		f.Projects = append(f.Projects, e)
		return nil
	})
	h.cmu.Unlock()
	if err != nil {
		return res, err
	}
	if start {
		blocks := []json.RawMessage{}
		if c.Startup != "" {
			head := fmt.Sprintf("[Startup instructions from the project %s (%s), for this new subproject: name %s, folder %s, parent %s. Follow them first, then work on the person's message below. dun_project_status reports how it ends; dun_project_instructions shows these again.]",
				parentTitle, c.StartupFrom, c.Slug, path, parent)
			blocks = append(blocks, instrPromptBlock(sectionStartup, parentTitle, c.StartupFrom, head, fillProject(c.Startup, e)))
		}
		blocks = append(blocks, textBlock(prompt))
		sid, err := a.startPromptedBy(ctx, path, req.From, blocks, func(sid string) {
			_ = h.update(func(f *projectsFile) error {
				if x := f.find(path); x != nil {
					x.Sessions = append(x.Sessions, agent+":"+sid)
				}
				return nil
			})
		})
		if err != nil {
			res.Warning = "made, but its session did not start: " + err.Error()
		} else {
			res.SessionID = sid
			res.Session = s.sessionName(ctx, agent, sid)
		}
	}
	res.Node = nodeAt(h.trees(s.sessionStates), path)
	return res, nil
}

func (s *Server) sessionName(ctx context.Context, agent, sid string) string {
	for _, e := range s.msg.who(ctx, "", "") {
		if e.ID == sid && e.Agent == agent {
			return e.Name
		}
	}
	return ""
}

// startPrompted starts a session in cwd as a client of the gateway's own and
// sends blocks as its first prompt (promptAs); before is told the session's
// id before the prompt goes.
func (a *Agent) startPrompted(ctx context.Context, cwd string, blocks []json.RawMessage, before func(sid string)) (string, error) {
	return a.startPromptedBy(ctx, cwd, "", blocks, before)
}

// startPromptedBy is startPrompted for a session another one starts:
// startedBy ("<agent>:<session>") goes on the new session's log header
// (logHeader.SpawnedBy), so the model puts it under its starter's ask.
func (a *Agent) startPromptedBy(ctx context.Context, cwd, startedBy string, blocks []json.RawMessage, before func(sid string)) (string, error) {
	w := &msgWaiter{id: "project-" + newConnID(), wake: make(chan struct{}, 1), startedBy: startedBy}
	ictx, cancel := context.WithTimeout(ctx, initTimeout+5*time.Second)
	defer cancel()
	if _, err := a.initialize(ictx, w, json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`)); err != nil {
		a.detach(w)
		return "", err
	}
	a.mu.Lock()
	a.fromClientLocked(w, request(1, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}))
	a.mu.Unlock()
	sid := ""
	for sid == "" {
		m, ok := w.next(ictx)
		if !ok {
			a.detach(w)
			return "", fmt.Errorf("%s did not start a session in time", a.Name)
		}
		if !m.isResponse() || string(m.get("id")) != "1" {
			continue
		}
		if e, failed := m.lookup("error"); failed {
			a.detach(w)
			var x struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(e, &x)
			return "", fmt.Errorf("%s refused session/new: %s", a.Name, x.Message)
		}
		var r struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.get("result"), &r)
		if sid = r.SessionID; sid == "" {
			a.detach(w)
			return "", fmt.Errorf("%s answered session/new with no session", a.Name)
		}
	}
	if before != nil {
		before(sid)
	}
	a.mu.Lock()
	a.promptAs(w, sid, blocks)
	a.mu.Unlock()
	return sid, nil
}

// promptAs sends blocks to session sid as w's prompt, and lets w go as soon
// as the turn has it: at the prompt's answer, or the first thing the agent
// asks (which then waits for a desk to open the session, as for a session
// no desk shows). a.mu is held.
func (a *Agent) promptAs(w *msgWaiter, sid string, blocks []json.RawMessage) {
	a.peers[w] = true
	a.fromClientLocked(w, request(2, "session/prompt", map[string]any{"sessionId": sid, "prompt": blocks}))
	go func() {
		defer a.detach(w)
		ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
		defer cancel()
		for {
			m, ok := w.next(ctx)
			if !ok {
				return
			}
			if m.isRequest() || (m.isResponse() && string(m.get("id")) == "2") {
				return
			}
		}
	}()
}

// promptSession sends blocks to a session the gateway holds: as a prompt
// when it is idle (or asleep: it is woken), else held for its turn's end.
// False when the gateway does not hold it.
func (a *Agent) promptSession(sid string, blocks []json.RawMessage) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sid]
	if s == nil || s.info == nil {
		return false
	}
	if s.prompting || s.steerTurn != "" {
		s.held = append(s.held, blocks...)
		return true
	}
	a.promptAs(&msgWaiter{id: "project-" + newConnID(), wake: make(chan struct{}, 1)}, sid, blocks)
	return true
}

// ---- finishing

// projectAction is Done and its follow-ups on the subproject at path:
// done (its teardown, or done when there is none), retry (the teardown
// again), force-done, reopen.
func (s *Server) projectAction(ctx context.Context, path, action, by string) (string, error) {
	h := s.projects
	f := h.load()
	e := f.find(path)
	if e == nil {
		return "", fmt.Errorf("%s: %w", path, errNotProject)
	}
	now := time.Now().UTC()
	switch action {
	case "reopen":
		return statusActive, h.update(func(f *projectsFile) error {
			if x := f.find(path); x != nil {
				x.Status, x.Teardown, x.Done = statusActive, nil, time.Time{}
			}
			return nil
		})
	case "force-done":
		return statusDone, h.update(func(f *projectsFile) error {
			if x := f.find(path); x != nil {
				x.Status, x.Teardown, x.Done = statusDone, nil, now
				x.Outcome = &projectOutcome{Status: statusDone, Reason: "marked done by " + by, At: now, By: by}
			}
			return nil
		})
	case "done", "retry":
	default:
		return "", fmt.Errorf("action %q: done, retry, force-done or reopen", action)
	}
	top := f.rootOf(path).Path
	text, from := "", ""
	if path != top {
		text, from = effectiveSection(filepath.Dir(path), top, sectionTeardown)
	}
	if text == "" {
		return statusDone, h.update(func(f *projectsFile) error {
			if x := f.find(path); x != nil {
				x.Status, x.Teardown, x.Done = statusDone, nil, now
			}
			return nil
		})
	}
	ownerTitle := f.titleAt(filepath.Dir(from))
	head := fmt.Sprintf("[Teardown instructions from the project %s (%s), to finish this subproject (%s). When it is finished, call dun_project_status with status \"done\". If it should stay open, call it with \"open\" and the reason. If you need the person, ask them; if you stop to wait for an answer, call it with \"blocked\" and the question.]",
		ownerTitle, from, path)
	blocks := []json.RawMessage{instrPromptBlock(sectionTeardown, ownerTitle, from, head, fillProject(text, e))}
	// It is finishing, in that session, before the prompt goes: a fast
	// agent's turn may end before the send returns (turnEnded).
	finishing := func(ref string) error {
		return h.update(func(f *projectsFile) error {
			if x := f.find(path); x != nil {
				x.Status = statusFinishing
				x.Teardown = &teardownState{Session: ref, Started: now, From: from}
				if !contains(x.Sessions, ref) {
					x.Sessions = append(x.Sessions, ref)
				}
			}
			return nil
		})
	}
	// Its last session the gateway holds, else a new one in its folder.
	for i := len(e.Sessions) - 1; i >= 0; i-- {
		an, sid, _ := strings.Cut(e.Sessions[i], ":")
		a := s.agent(an)
		if a == nil || !a.holds(sid) {
			continue
		}
		if err := finishing(e.Sessions[i]); err != nil {
			return "", err
		}
		if a.promptSession(sid, blocks) {
			return statusFinishing, nil
		}
	}
	an := e.Agent
	if a := s.agent(an); a == nil || a.isGone() {
		an = ""
		if d, ok := s.defaultEntry(); ok {
			an = d.ID
		}
	}
	a := s.agent(an)
	if a == nil {
		return "", errors.New("no agent on this host to run the teardown with")
	}
	var ferr error
	if _, err := a.startPrompted(ctx, path, blocks, func(sid string) { ferr = finishing(an + ":" + sid) }); err != nil {
		return "", fmt.Errorf("the teardown's session did not start: %w", err)
	}
	return statusFinishing, ferr
}

// holds reports whether the gateway holds session sid (a prompt reaches it).
func (a *Agent) holds(sid string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sid]
	return s != nil && s.info != nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// report records an agent's outcome for the subproject at path: done ends
// it, open puts it back to active with the reason, blocked keeps it as it is
// and says it waits on the person.
func (h *projectHub) report(path, status, reason, by string) (string, error) {
	switch status {
	case statusDone, "open", "blocked":
	default:
		return "", fmt.Errorf("status %q: done, open or blocked", status)
	}
	if status != statusDone && strings.TrimSpace(reason) == "" {
		return "", fmt.Errorf("%s needs a reason", status)
	}
	now := time.Now().UTC()
	out := ""
	err := h.update(func(f *projectsFile) error {
		x := f.find(path)
		if x == nil {
			return fmt.Errorf("%s: %w", path, errNotProject)
		}
		if f.rootOf(path) == x {
			return fmt.Errorf("%s is a top project: it has no status to report", path)
		}
		x.Outcome = &projectOutcome{Status: status, Reason: strings.TrimSpace(reason), At: now, By: by}
		switch status {
		case statusDone:
			x.Status, x.Teardown, x.Done = statusDone, nil, now
		case "open":
			x.Status, x.Teardown, x.Done = statusActive, nil, time.Time{}
		case "blocked":
			if x.Teardown != nil {
				x.Teardown.Stalled = false
			}
		}
		out = x.Status
		return nil
	})
	return out, err
}

// turnEnded marks a teardown stalled when its session's turn ended with no
// outcome reported since it started.
func (h *projectHub) turnEnded(agent, sid string) {
	ref := agent + ":" + sid
	f := h.load()
	hit := false
	for _, e := range f.Projects {
		if e.Status == statusFinishing && e.Teardown != nil && e.Teardown.Session == ref && !e.Teardown.Stalled &&
			(e.Outcome == nil || e.Outcome.At.Before(e.Teardown.Started)) {
			hit = true
		}
	}
	if !hit {
		return
	}
	_ = h.update(func(f *projectsFile) error {
		for _, e := range f.Projects {
			if e.Status == statusFinishing && e.Teardown != nil && e.Teardown.Session == ref &&
				(e.Outcome == nil || e.Outcome.At.Before(e.Teardown.Started)) {
				e.Teardown.Stalled = true
			}
		}
		return nil
	})
}

// sessionStates is each "agent:sid"'s state as the gateway holds it.
func (s *Server) sessionStates(refs []string) map[string]string {
	out := map[string]string{}
	for _, r := range refs {
		an, sid, _ := strings.Cut(r, ":")
		a := s.agent(an)
		if a == nil {
			continue
		}
		a.mu.Lock()
		if x := a.sessions[sid]; x != nil && x.info != nil {
			st := "idle"
			switch {
			case x.asleep():
				st = "asleep"
			case x.prompting || x.steerTurn != "":
				st = "working"
			}
			for _, q := range a.in {
				if q.sid == sid {
					st = "asking"
				}
			}
			out[r] = st
		}
		a.mu.Unlock()
	}
	return out
}

// ---- the tools, in dun-acp-msg

const projectsInstructions = " Projects: dun_projects lists this host's projects; dun_subproject makes a subproject of yours from a prompt and starts a session there (a dun session gets instead the lines that hand it to an owner, a delegated step of its plan); dun_project_instructions shows how subprojects start and finish here; dun_project_status reports a subproject's outcome (done, open, blocked)."

func projectTools() []map[string]any {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []map[string]any{
		{"name": "dun_projects", "description": "List this host's projects and subprojects as a tree: title, status (active, finishing, done), folder, sessions. The one your session works in is marked.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "dun_subproject", "description": "Make a subproject of your session's project (or of parent) from a prompt: a folder named from it, registered as a project, and (unless start is false) a session there whose first message is the project's startup instructions and the prompt. A dun session gets no session started (unless start is true): the answer is the lines that hand the subproject to an owner, a delegated step of its plan (delegate: spawn, folder:), its body the prompt and the startup instructions. Same host only.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"prompt"}, "properties": map[string]any{
				"prompt": str("what the subproject is for; its first message"),
				"slug":   str("its folder's name (lower case, '-'); default: from the prompt"),
				"agent":  str("the agent to start (dun_sessions shows agents in use); default: the host's"),
				"parent": str("the project to make it in (a folder); default: the project your session is in"),
				"start":  map[string]any{"type": "boolean", "description": "start a session with the prompt (default true; for a dun session, false: its plan's step delegates it)"},
				"for":    str("the step of your plan it is for, if any (a dun session's: the lines go on that step)"),
			}}},
		{"name": "dun_project_status", "description": "Report a subproject's outcome, usually at the end of its teardown: done (it moves to Done), open (it stays active; give the reason), blocked (it waits on the person; give the question).",
			"inputSchema": map[string]any{"type": "object", "required": []string{"status"}, "properties": map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"done", "open", "blocked"}},
				"reason": str("why it stays open, or the question it waits on"),
				"path":   str("the subproject's folder; default: the one your session is in"),
			}}},
		{"name": "dun_project_instructions", "description": "The startup instructions a new subproject of a folder gets, and the teardown that folder gets when it is done, with the files they come from (a '## Subprojects' section of AGENTS.md or CLAUDE.md, nearest folder up).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"path": str("a folder; default: your session's"),
			}}},
	}
}

// sessionCwd is the folder of the session a tool call comes from.
func (s *Server) sessionCwd(b mcpBinding) string {
	a := s.agent(b.agent)
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if x := a.sessions[b.sid]; x != nil {
		return x.cwd
	}
	return ""
}

// projectTool answers a projects tool; false when name is not one.
func (s *Server) projectTool(ctx context.Context, b mcpBinding, name string, raw json.RawMessage) (any, bool) {
	h := s.projects
	cwd := s.sessionCwd(b)
	var p struct {
		Prompt string `json:"prompt"`
		Slug   string `json:"slug"`
		Agent  string `json:"agent"`
		Parent string `json:"parent"`
		Start  *bool  `json:"start"`
		Status string `json:"status"`
		Reason string `json:"reason"`
		Path   string `json:"path"`
		For    string `json:"for"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return toolErr("arguments: " + err.Error()), true
		}
	}
	here := func() string {
		if e := func() *projectEntry { f := h.load(); return f.owner(filepath.Clean(cwd)) }(); e != nil {
			return e.Path
		}
		return ""
	}
	notIn := func() any {
		return toolErr(fmt.Sprintf("this session's folder (%s) is in no project on this host; the person marks one in the desk (Projects, Add project…), or name a project's folder", cwd))
	}
	switch name {
	case "dun_projects":
		return toolText(projectsText(h.trees(s.sessionStates), filepath.Clean(cwd))), true
	case "dun_subproject":
		parent := p.Parent
		if parent == "" {
			if parent = here(); parent == "" {
				return notIn(), true
			}
		}
		from := ""
		if b.sid != "" {
			from = b.agent + ":" + b.sid // the caller: what it starts is its child (docs/notes/stream-children.md)
		}
		// A dun caller's subproject is a step of its plan, delegated to an
		// owner there (docs/notes/stream-children.md, phase d): the folder is
		// made and registered, no session started, and the answer is the
		// step's lines. start: true asks for the session as before (an engine
		// that wants one); another agent's caller gets the session, as before.
		delegate := p.Start == nil && s.dunCaller(b)
		start := p.Start
		if delegate {
			no := false
			start = &no
		}
		res, err := s.newSubproject(ctx, subprojectReq{Parent: parent, Prompt: p.Prompt, Slug: p.Slug, Agent: p.Agent, Start: start, From: from})
		if err != nil {
			return toolErr(err.Error()), true
		}
		if delegate {
			return toolText(delegateLines(res, strings.TrimSpace(p.Prompt), strings.TrimSpace(p.For))), true
		}
		var out strings.Builder
		fmt.Fprintf(&out, "made %s (%s)\n", res.Path, res.Title)
		if res.StartupFrom != "" {
			fmt.Fprintf(&out, "startup instructions from %s\n", res.StartupFrom)
		}
		if res.SessionID != "" {
			fmt.Fprintf(&out, "session %s (%s, id %s) started with the prompt; dun_send reaches it\n", res.Session, res.Agent, res.SessionID)
		}
		if res.Warning != "" {
			out.WriteString(res.Warning + "\n")
		}
		return toolText(out.String()), true
	case "dun_project_status":
		path := p.Path
		if path == "" {
			if path = here(); path == "" {
				return notIn(), true
			}
		}
		st, err := h.report(filepath.Clean(path), p.Status, p.Reason, s.sessionName(ctx, b.agent, b.sid))
		if err != nil {
			return toolErr(err.Error()), true
		}
		return toolText(fmt.Sprintf("%s is %s now", path, st)), true
	case "dun_project_instructions":
		path := p.Path
		if path == "" {
			path = cwd
		}
		in, err := h.instructions(filepath.Clean(path))
		if err != nil {
			return toolErr(err.Error()), true
		}
		var out strings.Builder
		fmt.Fprintf(&out, "%s (in the project %s)\n\n", in.Path, in.Project)
		if in.Startup != "" {
			fmt.Fprintf(&out, "Startup of its new subprojects, from %s:\n%s\n\n", in.StartupFrom, in.Startup)
		} else {
			out.WriteString("No startup instructions (a '## Subprojects' / '### Startup' section of AGENTS.md here or above would give them).\n\n")
		}
		if in.Teardown != "" {
			fmt.Fprintf(&out, "Its teardown when done, from %s:\n%s\n", in.TeardownFrom, in.Teardown)
		} else {
			out.WriteString("No teardown instructions: Done marks it done.\n")
		}
		return toolText(out.String()), true
	}
	return nil, false
}

// dunCaller says whether the tool call comes from a dun session: its plan
// can delegate the subproject to an owner.
func (s *Server) dunCaller(b mcpBinding) bool {
	if b.sid == "" {
		return false
	}
	a := s.agent(b.agent)
	return a != nil && s.isDunAgent(a)
}

// delegateLines is dun_subproject's answer to a dun caller: the folder made,
// and the step's lines that hand it to an owner there (delegate: spawn,
// folder:), its body the work and the startup the owner follows first.
func delegateLines(res subprojectRes, prompt, forStep string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "made %s (%s), a subproject; no session started.\n", res.Path, res.Title)
	where := "a new step of your plan ($DUN_PLAN)"
	if forStep != "" {
		where = "step " + forStep + " of your plan ($DUN_PLAN)"
	}
	fmt.Fprintf(&out, "Hand it to an owner of its own: put these lines on %s and save; dun spawns the owner in the folder, the step needs its result and is tracked.\n\n", where)
	fmt.Fprintf(&out, "delegate: spawn\nfolder: %s\n\nIts body, what the owner gets:\n\n%s\n", res.Path, prompt)
	if res.Startup != "" {
		fmt.Fprintf(&out, "\nStartup of this subproject, from %s: follow it first.\n%s\n", res.StartupFrom, res.Startup)
	}
	return out.String()
}

// projectsText is the tree as indented lines for a tool.
func projectsText(ns []*ProjectNode, cwd string) string {
	if len(ns) == 0 {
		return "no projects on this host (the person marks one in the desk: Projects, Add project…)"
	}
	var b strings.Builder
	var walk func(n *ProjectNode, depth int)
	walk = func(n *ProjectNode, depth int) {
		fmt.Fprintf(&b, "%s%s [%s] %s", strings.Repeat("  ", depth), n.Title, n.Status, n.Path)
		if len(n.Sessions) > 0 {
			var ss []string
			for _, x := range n.Sessions {
				ss = append(ss, x.Agent+":"+x.ID+" "+x.State)
			}
			fmt.Fprintf(&b, " sessions: %s", strings.Join(ss, ", "))
		}
		if n.Teardown != nil && n.Teardown.Stalled {
			b.WriteString(" (teardown did not finish)")
		}
		if n.Outcome != nil && n.Outcome.Status != statusDone && n.Outcome.Reason != "" {
			fmt.Fprintf(&b, " (%s: %s)", n.Outcome.Status, n.Outcome.Reason)
		}
		if within(n.Path, cwd) && !anyChildHolds(n, cwd) {
			b.WriteString(" (you are here)")
		}
		b.WriteString("\n")
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	for _, n := range ns {
		walk(n, 0)
	}
	return b.String()
}

func anyChildHolds(n *ProjectNode, p string) bool {
	for _, c := range n.Children {
		if within(c.Path, p) {
			return true
		}
	}
	return false
}
