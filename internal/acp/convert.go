package acp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// promptText is an ACP prompt as the text of one dun user message. Text is
// kept as typed; a resource link names its file (the model reads it with
// its tools); an embedded resource is quoted with its URI. An image gets a
// note here: a steering message carries none (promptParts has the images of
// a prompt). Audio is dropped with a note.
func promptText(blocks []sdk.ContentBlock) string {
	text, _ := promptParts(blocks, "", nil)
	return text
}

// promptParts is promptText and the images of the prompt: with a counter,
// each usable image block becomes its label in the text and an image to
// send (images.go). n counts the session's images, so labels do not repeat
// across prompts. With n nil, images are not taken and a note stands.
func promptParts(blocks []sdk.ContentBlock, cwd string, n *int) (string, []proto.Image) {
	var imgs []proto.Image
	var parts []string
	for _, b := range blocks {
		switch {
		case b.Text != nil:
			parts = append(parts, b.Text.Text)
		case b.ResourceLink != nil:
			parts = append(parts, "[file: "+uriPath(b.ResourceLink.Uri)+"]")
		case b.Resource != nil:
			r := b.Resource.Resource
			switch {
			case r.TextResourceContents != nil:
				t := r.TextResourceContents
				parts = append(parts, "["+uriPath(t.Uri)+"]\n```\n"+strings.TrimRight(t.Text, "\n")+"\n```")
			case r.BlobResourceContents != nil:
				parts = append(parts, "["+uriPath(r.BlobResourceContents.Uri)+": binary, not included]")
			}
		case b.Image != nil:
			if n == nil {
				parts = append(parts, "[an image was attached; a steering message cannot carry images]")
				break
			}
			t, img := imageBlock(b.Image, cwd, n)
			parts = append(parts, t)
			if img != nil {
				imgs = append(imgs, *img)
			}
		case b.Audio != nil:
			parts = append(parts, "[audio was attached; dun's ACP bridge does not pass audio]")
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n")), imgs
}

// uriPath is a file: URI's path, any other URI as it is.
func uriPath(u string) string {
	if p, err := url.Parse(u); err == nil && p.Scheme == "file" && p.Path != "" {
		return p.Path
	}
	return u
}

// planEntries flattens dun's plan tree into ACP's flat list, in tree order.
// A node under several parents is listed once (its repeats are skipped), a
// dropped one not at all, nor the ask node (proto.AskTag): the fold's
// bookkeeping, rewritten only when the fold runs, so as an entry it sat
// stale and large in the editor while the work moved on (Carl 2026-12-11).
// A plan of only that node sends no entries, which clears the editor's.
//
// Blocked is pending, as ACP has no blocked status, so its text says it.
// Until 2026-12-07 a node blocked on the person read as an untouched todo,
// its question nowhere (i_1m92ax8046wc7yxanm0hjs): now a blocked node no
// child owns reads "Waiting on you: <why> (<title>)"; one a child owns
// waits on that child, and reads "Blocked: <title>: <why>" at medium.
// Waiting on you is the least urgent of what waits on the person (Carl
// 2026-12-07: a permission, then a question, then waiting on you; ask.go):
// a permission or question the engine holds open is the editor's request or
// form, never a plan entry, so an entry here is never one. Within the plan
// it is still high: it is the person's to act on, where a ready todo, also
// high, is the agent's. A node's why is free text, with no kind to tell a
// question it waits on from other waiting, so every such node is plain
// waiting.
//
// A doing step a spawned child works ("child <session id>", 6d) says so;
// the desk links it to the child's session (entryMeta's session). The
// turn may end while children work (USER 2026-12-01).
func planEntries(p *proto.Plan) []sdk.PlanEntry {
	out := []sdk.PlanEntry{}
	for _, r := range p.Rows {
		if r.Repeat || r.Status == "dropped" || proto.IsAskNode(r.Details) {
			continue // the ask node is bookkeeping, not a step (proto.AskTag)
		}
		e := sdk.PlanEntry{Content: r.Title, Priority: sdk.PlanEntryPriorityMedium, Status: sdk.PlanEntryStatusPending}
		switch r.Status {
		case "doing":
			e.Status = sdk.PlanEntryStatusInProgress
			if n, ok := childOwner(r.Owner); ok {
				e.Content += " (child " + strconv.Itoa(n) + ")" // an older engine's in-process child
			} else if strings.HasPrefix(r.Owner, "child ") {
				e.Content += " (a child session works it)" // a step's spawned child (6d)
			}
		case "done":
			e.Status = sdk.PlanEntryStatusCompleted
		case "blocked":
			e.Content = blockedText(r)
			if onPerson(r) {
				e.Priority = sdk.PlanEntryPriorityHigh // the person's to act on
			}
		}
		e.Meta = entryMeta(r)
		if r.Ready && e.Status == sdk.PlanEntryStatusPending {
			e.Priority = sdk.PlanEntryPriorityHigh // it can start now
		}
		out = append(out, e)
	}
	return out
}

// onPerson: a blocked node waits on the person, not on a child that owns it.
func onPerson(r proto.PlanNode) bool {
	return r.Status == "blocked" && waitingOn(r) == "you"
}

// waitingOn is who or what a blocked node waits on: "you" (the person),
// "child N", another name or step, or "" (not said: blocked on its own
// work). The blocker field decides when the node has one (planfile
// MetaBlockedBy). Without one, a child owner is that child, and a step dun
// gave the parent (owner "parent") is not the person's: its reason named
// someone else and it read as waiting on you (Carl 2026-12-15,
// i_1m9y3ts2efmrtbcnsd87zv). A node with neither keeps the older meaning,
// waiting on you.
func waitingOn(r proto.PlanNode) string {
	if b := strings.TrimSpace(r.BlockedBy); b != "" {
		if planfile.OnPerson(b) {
			return "you"
		}
		return b
	}
	if n, ok := childOwner(r.Owner); ok {
		return "child " + strconv.Itoa(n)
	}
	if strings.HasPrefix(r.Owner, "child ") {
		return r.Owner // a step's spawned child: "child <session id>" (6d)
	}
	if r.Owner == "parent" {
		return ""
	}
	return "you"
}

// blockedText is a blocked node's entry text (planEntries).
func blockedText(r proto.PlanNode) string {
	on := waitingOn(r)
	head := "Blocked: "
	if on != "you" && on != "" && !strings.HasPrefix(on, "child ") {
		head = "Blocked on " + on + ": " // a person, step or other blocker the plan names
	}
	switch {
	case on != "you" && r.Why != "":
		return head + r.Title + ": " + r.Why
	case on != "you":
		return head + r.Title
	case r.Why != "" && r.Why != planfile.AskNodeWhy: // an ask node's title is its question
		return "Waiting on you: " + r.Why + " (" + r.Title + ")"
	}
	return "Waiting on you: " + r.Title
}

// entryMeta is an entry's _meta, nil for one with nothing to add. A
// blocked one: {"dun": {"status": "blocked", "waitingOn": "you", "child
// N", a name or step (left out: not said), "why": ..., "readyWhen": ...}}.
// ACP's status has no blocked, so the text says it (blockedText) and this
// says it to an editor that reads dun's _meta, without parsing the text.
// A step a spawned child works (owner "child <session id>") adds
// "session", the child's id: the desk links the entry to that session's
// window and says its state from dund's rows (Carl 2026-12-18,
// docs/decisions.md "The plan sheet shows its sub-agents"; 6f).
// A node waiting on you adds "step", its id: the desk's plan sheet opens
// the node's item in Waiting on you, where it is answered (a main agent's
// ask node, docs/asks.md "The main chat never blocks itself").
func entryMeta(r proto.PlanNode) sdk.Meta {
	var m struct {
		Status    string `json:"status,omitempty"`
		WaitingOn string `json:"waitingOn,omitempty"`
		Why       string `json:"why,omitempty"`
		ReadyWhen string `json:"readyWhen,omitempty"`
		Step      string `json:"step,omitempty"`
		Session   string `json:"session,omitempty"`
	}
	if r.Status == "blocked" {
		m.Status, m.WaitingOn, m.Why, m.ReadyWhen = "blocked", waitingOn(r), r.Why, r.ReadyWhen
		if m.WaitingOn == "you" {
			m.Step = r.ID
		}
	}
	if id, ok := strings.CutPrefix(r.Owner, "child "); ok {
		if _, legacy := childOwner(r.Owner); !legacy {
			m.Session = strings.TrimSpace(id)
		}
	}
	if m.Status == "" && m.Session == "" {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return sdk.Meta{"dun": b}
}

// openNote is what the turn's end says of the nodes it left open that do
// not wait on the person (waitingNote has those): each todo, doing, and
// blocked-on-a-child node's title and status. "" with none. A turn may end
// with them open, by design (children work on; the idle check was spent),
// but a silent end read as done with the list stale
// (i_1m92ax8046wc7yxanm0hjs, proposal 3).
func openNote(p *proto.Plan) string {
	if p == nil {
		return ""
	}
	var lines []string
	for _, r := range p.Rows {
		if r.Repeat || onPerson(r) || proto.IsAskNode(r.Details) {
			continue
		}
		st := r.Status
		switch r.Status {
		case "todo":
		case "doing", "blocked":
			if n, ok := childOwner(r.Owner); ok {
				st += ", child " + strconv.Itoa(n)
			} else if strings.HasPrefix(r.Owner, "child ") {
				st += ", " + r.Owner
			}
			if r.Status == "blocked" && r.Why != "" {
				st += ": " + r.Why
			}
		default:
			continue
		}
		lines = append(lines, "- "+r.Title+" ("+st+")")
	}
	if len(lines) == 0 {
		return ""
	}
	return "Left open:\n" + strings.Join(lines, "\n")
}

// turnEndNote is what a turn's end says of the plan: the questions that
// wait on the person, then what else it left open.
func turnEndNote(p *proto.Plan) string {
	var parts []string
	for _, n := range []string{waitingNote(p), openNote(p)} {
		if n != "" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, "\n\n")
}

// waitingNote is what the turn's end says of the nodes blocked on the
// person: each one's title and question. "" with none. The plan entry
// alone is easy to miss: the turn ends "done" and the editor's last word
// is the model's, so the question goes unseen (i_1m92ax8046wc7yxanm0hjs,
// 2026-12-07).
func waitingNote(p *proto.Plan) string {
	if p == nil {
		return ""
	}
	var lines []string
	for _, r := range p.Rows {
		if r.Repeat || !onPerson(r) {
			continue
		}
		line := "- " + r.Title
		if r.Why != "" {
			line += ": " + r.Why
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "Waiting on you:\n" + strings.Join(lines, "\n")
}

// childOwner is the child number in a step's owner line: "child N"
// or "agent:N" (a plan node).
func childOwner(owner string) (int, bool) {
	rest, ok := strings.CutPrefix(owner, "child ")
	if !ok {
		rest, ok = strings.CutPrefix(owner, "agent:")
	}
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(rest))
	return n, err == nil
}

// planText is the bare /plan's answer as text: the editor's plan panel has
// the entries, but a command with no text reads as one that did nothing.
// The same rows as planEntries, indented by depth, each with its status.
func planText(p *proto.Plan) string {
	var b strings.Builder
	done, total := p.Done, p.Total
	for _, r := range p.Rows {
		if !r.Repeat && proto.IsAskNode(r.Details) {
			total-- // bookkeeping, not a step (proto.AskTag)
			if r.Status == "done" {
				done--
			}
		}
	}
	fmt.Fprintf(&b, "plan: %d of %d done", max(done, 0), max(total, 0))
	if p.Mode {
		b.WriteString(" · plan mode on")
	}
	n := 0
	for _, r := range p.Rows {
		if r.Repeat || r.Status == "dropped" || proto.IsAskNode(r.Details) {
			continue
		}
		n++
		st := r.Status
		if onPerson(r) {
			st = "waiting on you"
		}
		line := "\n" + strings.Repeat("  ", r.Depth) + "- " + r.Title + " (" + st
		if r.Status == "blocked" && r.Why != "" {
			line += ": " + r.Why
		}
		b.WriteString(line + ")")
	}
	if n == 0 {
		return "plan: empty"
	}
	return b.String()
}

// mcpToolsText is /mcp tools' answer as text: its message (the bare form's
// cost listing, a toggle's line, an error), then the server's tools.
func mcpToolsText(m *proto.McpTools) string {
	var lines []string
	if m.Message != "" {
		lines = append(lines, m.Message)
	}
	if len(m.Tools) > 0 {
		lines = append(lines, m.Server+" tools:")
	}
	for _, t := range m.Tools {
		state := "on"
		if !t.Enabled {
			state = "off"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s · %d tokens", t.Name, state, t.Tokens))
	}
	if len(lines) == 0 {
		return m.Server + ": no tools"
	}
	return strings.Join(lines, "\n")
}

// suggestionsText is /suggest's answer as text.
func suggestionsText(s *proto.Suggestions) string {
	if len(s.Items) == 0 {
		return "no suggestions"
	}
	lines := []string{"suggestions:"}
	for _, it := range s.Items {
		lines = append(lines, "  - "+it.Text)
	}
	return strings.Join(lines, "\n")
}

// availableCommands is dun's command table as ACP's: a command that takes
// arguments says what in its hint.
func availableCommands(c *proto.Commands) []sdk.AvailableCommand {
	out := []sdk.AvailableCommand{}
	for _, it := range c.Items {
		ac := sdk.AvailableCommand{Name: it.Name, Description: it.Description}
		hint := it.Usage
		if hint == "" && len(it.Choices) > 0 {
			vals := make([]string, len(it.Choices))
			for i, ch := range it.Choices {
				vals[i] = ch.Value
			}
			hint = strings.Join(vals, "|")
		}
		if hint != "" || it.Text {
			if hint == "" {
				hint = "text"
			}
			ac.Input = &sdk.AvailableCommandInput{Unstructured: &sdk.UnstructuredCommandInput{Hint: hint}}
		}
		out = append(out, ac)
	}
	return out
}

// replayItems is a conversation's history as the updates session/load
// streams before it answers: the messages, the thinking, and each tool call
// with its result. Notifications and command lines are dun's own and are
// left out; an entry's record seq is sent after its items, its
// notification's included. A result with no edits recorded (a session from before the
// edits sidecar, or one an engine with no client wrote) has its diff made
// from its call's arguments (argEdits).
func replayItems(items []proto.HistoryItem, cwd string) []sdk.SessionUpdate {
	var out []sdk.SessionUpdate
	args := map[string]map[string]any{}
	for i, it := range items {
		if it.Kind == "tool_call" && it.CallID != "" {
			args[it.CallID] = it.Args
		}
		if it.Kind == "tool_result" && len(it.Edits) == 0 && !it.IsError {
			it.Edits = argEdits(it.Tool, args[it.CallID], cwd)
		}
		before := len(out)
		switch it.Kind {
		case proto.NoticeBrief:
			out = append(out, briefUpdate(it.Content))
		case "user":
			out = append(out, sdk.UpdateUserMessageText(it.Content))
		case "assistant":
			if strings.TrimSpace(it.Content) != "" {
				out = append(out, sdk.UpdateAgentMessageText(it.Content))
			}
		case "reasoning":
			out = append(out, sdk.UpdateAgentThoughtText(it.Content))
		case "tool_call":
			out = append(out, startCall(&proto.ToolCall{CallID: it.CallID, Tool: it.Tool, Args: it.Args, TitleForUser: it.TitleForUser}, cwd))
		case "tool_result":
			out = append(out, endCall(&proto.ToolResult{CallID: it.CallID, Tool: it.Tool, Result: it.Content, IsError: it.IsError, Edits: it.Edits}))
		}
		// The entry's record seq on its last item's update, as live; on
		// an update of its own when that one carries none (a notification,
		// reasoning).
		if s := it.RecordSeq; s > 0 && (i+1 == len(items) || items[i+1].RecordSeq != s) {
			if n := len(out); n > before && carriesSeq(out[n-1]) {
				out[n-1] = withRecordSeq(out[n-1], s)
			} else {
				out = append(out, recordSeqUpdate(s))
			}
		}
	}
	return out
}

// briefUpdate is a sub-agent's brief (a discussion's, in its system
// prompt, not its conversation) as a user_message_chunk the desk folds:
// its text marked _meta["dunacp/instructions"] {kind: "brief"}, the mark
// a project's startup instructions carry (internal/acpgw projectsrun.go).
// An editor that reads no _meta shows it as a message.
func briefUpdate(text string) sdk.SessionUpdate {
	b := sdk.TextBlock(text)
	b.Text.Meta = sdk.Meta{"dunacp/instructions": json.RawMessage(`{"kind":"brief","from":"its parent"}`)}
	return sdk.UpdateUserMessage(b)
}

// argEdits are the edits a file tool's arguments say it made: each {old,
// new} of file_edit (edits[], or old and new; dun's write with old and
// new) as a diff of the two texts, and a whole-file write's content as a
// new file's. None for any other call, or a path that is not a file's
// ("$DUN_PLAN"): a section or node write's content is a part of the file.
func argEdits(tool string, args map[string]any, cwd string) []proto.FileEdit {
	path, _ := args["path"].(string)
	path = strings.TrimSpace(path)
	if path == "" || strings.HasPrefix(path, "$") {
		return nil
	}
	if !filepath.IsAbs(path) {
		if cwd == "" {
			return nil
		}
		path = filepath.Join(cwd, path)
	}
	switch tool {
	case "file_edit", "write":
		var out []proto.FileEdit
		pair := func(m map[string]any) {
			o, okO := m["old"].(string)
			n, okN := m["new"].(string)
			if okO && okN {
				out = append(out, proto.FileEdit{Path: path, OldText: o, NewText: n})
			}
		}
		if list, ok := args["edits"].([]any); ok {
			for _, e := range list {
				if m, ok := e.(map[string]any); ok {
					pair(m)
				}
			}
		} else {
			pair(args)
		}
		if len(out) > 0 || tool == "file_edit" {
			return out
		}
		fallthrough
	case "file_write":
		_, section := args["section"]
		_, node := args["node"]
		if c, ok := args["content"].(string); ok && !section && !node {
			return []proto.FileEdit{{Path: path, NewText: c, Created: true}}
		}
	}
	return nil
}

// recordSeqKey is the _meta key of an entry's seq in the session's record
// (docs/acp.md "Updates").
const recordSeqKey = "dun/recordSeq"

// withRecordSeq puts an entry's record seq on its own update's _meta: a
// tool_call, a tool_call_update, an agent or user message chunk. 0: u as
// it is. Any other kind: u as it is (recordSeqUpdate goes apart).
func withRecordSeq(u sdk.SessionUpdate, seq uint64) sdk.SessionUpdate {
	if seq == 0 {
		return u
	}
	v := json.RawMessage(strconv.FormatUint(seq, 10))
	set := func(m sdk.Meta) sdk.Meta {
		if m == nil {
			m = sdk.Meta{}
		}
		m[recordSeqKey] = v
		return m
	}
	switch {
	case u.ToolCall != nil:
		u.ToolCall.Meta = set(u.ToolCall.Meta)
	case u.ToolCallUpdate != nil:
		m, _ := u.ToolCallUpdate.Meta.Value()
		u.ToolCallUpdate.Meta = sdk.PatchSet(set(m))
	case u.AgentMessageChunk != nil:
		u.AgentMessageChunk.Meta = set(u.AgentMessageChunk.Meta)
	case u.UserMessageChunk != nil:
		u.UserMessageChunk.Meta = set(u.UserMessageChunk.Meta)
	}
	return u
}

// carriesSeq: withRecordSeq puts the seq on u.
func carriesSeq(u sdk.SessionUpdate) bool {
	return u.ToolCall != nil || u.ToolCallUpdate != nil || u.AgentMessageChunk != nil || u.UserMessageChunk != nil
}

// recordSeqUpdate is the session_info_update that says an entry is in the
// session's record at seq, for an entry whose own update carries none.
func recordSeqUpdate(seq uint64) sdk.SessionUpdate {
	return sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{
		Meta: sdk.PatchSet(sdk.Meta{recordSeqKey: json.RawMessage(strconv.FormatUint(seq, 10))}),
	}}
}
