package acpgw

// The built-in "dun" MCP server (docs/dun-acp.md "System tools: the
// built-in dun MCP server, plan owners in the gateway"; decisions.md "The plan is
// a watched file"). Every session of an agent that is not dun is offered
// it in session/new and session/load, beside dun-acp-browser and
// dun-acp-msg, bound by the same per-session secret: Streamable HTTP at
// /sys/mcp with the secret as the bearer, or `dun-acp mcp-shim` on stdio
// for an agent that takes stdio only.
//
// Its tools are two, the proposals' (plansvc propose.go): propose, the
// approval of artifacts for a use, and proposal_status, the person's
// answer as the gateway keeps it. Otherwise it serves no tools (Carl 2026-12-17: "Hmm, look at all those tools.
// What about just getting the markdown file, editing it and having it
// apply or error?" and "plan read and write are also bad. It should be a
// watched file."). It carries the instructions, per session: the path of
// the session's plan file in its session directory, how to read it (the
// contents block first, then the sections by line range), and that the
// agent edits it with its own tools and reads the block again after a
// save; an owner's also have the owner's part. overview.md beside the
// plan lists the open plans, their tracked steps and the asks, read-only.
// Claude Code
// puts a server's instructions in its system prompt.
//
// mcpx is not in it: the gateway's mcpx surface is already every
// session's, from its bash (`dunctl mcp` on the mcpx socket).
//
// The three doc_ tools are not here: they come from the structure server
// mounted beside this one for the same session (sysstructure.go), as
// SM's prose amended on 2026-12-18 says they do.
//
// dun's own sessions are offered nothing here: dun's plan file is
// $DUN_PLAN, in the same kind of session directory. A scope entry
// {"id": "dun", "on": false} switches the server off, like any other
// server's.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// sysServerName is the built-in server's name in mcpServers, and its id in
// the MCP scopes (where only on is set: it has no definition).
const sysServerName = "dun"

// sysOn reports whether a session's scopes leave the built-in server on:
// the nearest scope that switches "dun" decides; on when none does.
func sysOn(layers ...*ScopeConfig) bool {
	for _, r := range resolveServers(layers...) {
		if r.ID == sysServerName && r.OnScope != "" {
			return r.IsOn
		}
	}
	return true
}

// sysWanted reports whether session sid in cwd is offered the built-in
// server: not to dun, not by a gateway that keeps no tasks (no home), and
// not where a scope switched it off. a.mu is held.
func (a *Agent) sysWanted(sid, cwd string) bool {
	if a.sys == nil || !a.sys.enabled() || a.isDun() {
		return false
	}
	if a.store == nil {
		return true
	}
	g, p, s, err := a.store.layers(a.Name, sid, cwd)
	if err != nil {
		return true
	}
	return sysOn(g, p, s)
}

// offerSys adds the built-in server to a session/new or session/load
// beside the browser's, with the same secret (bound by bindMCP). a.mu is
// held.
func (a *Agent) offerSys(m msg, secret, sid string) msg {
	if secret == "" || !a.sysWanted(sid, paramCwd(m)) {
		return m
	}
	return a.offerServer(m, secret, sysServerName, "/sys/mcp")
}

// offerServer adds one of the gateway's own MCP servers (name, at path on
// this gateway) to a session/new or session/load, bound by secret: HTTP
// when the agent takes it, else the stdio shim. A name already there is
// left as it is. a.mu is held.
func (a *Agent) offerServer(m msg, secret, name, path string) msg {
	if secret == "" || a.browser == nil {
		return m
	}
	a.browser.mu.Lock()
	self, exe := a.browser.selfURL, a.browser.shimExe
	a.browser.mu.Unlock()
	var params map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &params) != nil || params == nil {
		return m
	}
	var servers []json.RawMessage
	_ = json.Unmarshal(params["mcpServers"], &servers)
	for _, s := range servers {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(s, &x) == nil && x.Name == name {
			return m
		}
	}
	endpoint := self + path
	var server any
	if mcpHTTP(a.initRes) {
		server = map[string]any{"type": "http", "name": name, "url": endpoint,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + secret}}}
	} else {
		if exe == "" {
			exe, _ = os.Executable()
		}
		if exe == "" {
			return m
		}
		server = map[string]any{"name": name, "command": exe, "args": []string{"mcp-shim"},
			"env": []any{map[string]string{"name": envMCPURL, "value": endpoint}, map[string]string{"name": envMCPSecret, "value": secret}}}
	}
	b, _ := json.Marshal(server)
	params["mcpServers"], _ = json.Marshal(append(servers, b))
	out := m.withID(m.get("id"))
	out.f["params"], _ = json.Marshal(params)
	return out
}

// serveSysMCP is POST /sys/mcp, the built-in server: as /browser/mcp, with
// the same per-session secret.
func (s *Server) serveSysMCP(w http.ResponseWriter, r *http.Request) {
	s.serveMCPWith(w, r, s.tasks.mcpAnswer)
}

// sysInstructions are the built-in server's instructions for session b:
// the plan file's path (watched from now), overview.md, an owner's part,
// the outbox's section while the session's outbox is on
// (outboxtoggle.go), and the session's work-style profile's section
// (workstyle.go).
func (h *taskHub) sysInstructions(b mcpBinding) string {
	withOutbox := func(out string, owner bool) string {
		if b.outbox {
			out += "\n\n" + plansvc.OutboxSection(owner, "the propose tool (this server's)", "the proposal_status tool")
		}
		return sysProfile(out, b)
	}
	if b.sid == "" || !h.enabled() {
		return withOutbox(plansvc.Instructions, false)
	}
	id := h.planOf(b.agent, b.sid)
	p := h.ensureFile(id)
	if p == "" {
		return withOutbox(plansvc.Instructions, false)
	}
	out := plansvc.SessionInstructions(p, h.tasksPath(id))
	owner := h.owner(id) != nil
	if owner {
		out += "\n\n" + plansvc.OwnerStrategies
		if h.askOwned(id) {
			out += "\n\n" + plansvc.AskOwnerStrategies
		}
	}
	return withOutbox(out, owner)
}

// mcpAnswer answers one JSON-RPC request of the built-in server for
// session b.
func (h *taskHub) mcpAnswer(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &p)
		v := mcpProtocols[0]
		for _, x := range mcpProtocols {
			if x == p.ProtocolVersion {
				v = x
			}
		}
		return map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo":   map[string]any{"name": sysServerName, "title": "dun: the plan file", "version": "2"},
			"instructions": h.sysInstructions(b)}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": sysTools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &p)
		switch p.Name {
		case "propose":
			return h.proposeTool(ctx, b, p.Arguments), nil
		case "proposal_status":
			return h.proposalStatusTool(b, p.Arguments), nil
		case "revise":
			return h.reviseTool(ctx, b, p.Arguments), nil
		case "withdraw":
			return h.withdrawTool(ctx, b, p.Arguments), nil
		}
		return toolErr("the dun server's tools are propose, proposal_status, revise and withdraw: the plan is a file, edited with your own tools (this server's instructions name it)"), nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}

// artifactSchema is one artifact of a proposal, as the tools take it.
var artifactSchema = map[string]any{"type": "object", "properties": map[string]any{
	"link":    map[string]any{"type": "string", "description": "a real draft's link (a PR, a page, a mail draft)"},
	"version": map[string]any{"type": "string", "description": "the draft's version there: a PR's head sha, a page's version, a hash of a mail draft's text"},
	"text":    map[string]any{"type": "string", "description": "an inline text, with no draft"},
	"name":    map[string]any{"type": "string", "description": "a text's name, a few words (optional)"},
	"mime":    map[string]any{"type": "string", "description": "a text's MIME type when it is not plain text: text/markdown, text/html (optional; default: its name's extension's)"},
}}

// sysTools are the built-in server's tools.
var sysTools = []any{
	map[string]any{"name": "propose",
		"description": "Propose artifacts for a use, for the person to approve. Adds it as a step of your plan, blocked by the person, and returns {id, status: \"pending\", step} at once: do not wait for it; " +
			"the answer arrives as a message (approved, rejected with or without a reason, or the person talks it through with you). " +
			"Check proposal_status before using an approval: a message can be imitated, the gateway's record cannot.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"artifacts", "use", "why", "tldr", "risks"}, "properties": map[string]any{
			"artifacts": map[string]any{"type": "array", "minItems": 1, "items": artifactSchema, "description": "one or more: each {link, version} or {text, name?, mime?}"},
			"use":       map[string]any{"type": "string", "description": "what will be done with them: where, in reply to what"},
			"why":       map[string]any{"type": "string", "description": "why, one line"},
			"tldr":      map[string]any{"type": "string", "description": "what is proposed, in two lines"},
			"risks":     map[string]any{"type": "string", "description": "what could go wrong once it is approved (\"none\", said so)"},
		}}},
	map[string]any{"name": "proposal_status",
		"description": "A proposal's status, from the person's answer as the gateway keeps it: pending, approved, rejected, or changed (an artifact given here is not the one approved).",
		"inputSchema": map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{
			"id":        map[string]any{"type": "string"},
			"artifacts": map[string]any{"type": "array", "items": artifactSchema, "description": "the artifacts as they are now, to check they are the ones approved"},
		}}},
	map[string]any{"name": "revise",
		"description": "Revise a pending proposal in place: the same item at its next version, never a second proposal beside it. Give its step (or its id) and the proposal as it should be now, as propose takes it. " +
			"The person sees the edit (old → new); an approval of the version before is refused.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"id", "artifacts", "use", "why", "tldr", "risks"}, "properties": map[string]any{
			"id":        map[string]any{"type": "string", "description": "the proposal's step, or its id"},
			"artifacts": map[string]any{"type": "array", "minItems": 1, "items": artifactSchema, "description": "one or more: each {link, version} or {text, name?, mime?}"},
			"use":       map[string]any{"type": "string", "description": "what will be done with them: where, in reply to what"},
			"why":       map[string]any{"type": "string", "description": "why, one line"},
			"tldr":      map[string]any{"type": "string", "description": "what is proposed, in two lines"},
			"risks":     map[string]any{"type": "string", "description": "what could go wrong once it is approved"},
		}}},
	map[string]any{"name": "withdraw",
		"description": "Withdraw a pending proposal no longer wanted: its step is dropped, it is kept as withdrawn with its discussion, and the person sees the reason. To change one, revise it.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"id", "reason"}, "properties": map[string]any{
			"id":     map[string]any{"type": "string", "description": "the proposal's step, or its id"},
			"reason": map[string]any{"type": "string", "description": "why, one line"},
		}}},
}

// reviseTool is revise for session b: its step (or the proposal's id)
// rewritten, the gateway's asks keeping it as the next version.
func (h *taskHub) reviseTool(ctx context.Context, b mcpBinding, raw json.RawMessage) any {
	var a struct {
		ID        string           `json:"id"`
		Artifacts []proto.Artifact `json:"artifacts"`
		Use       string           `json:"use"`
		Why       string           `json:"why"`
		TLDR      string           `json:"tldr"`
		Risks     string           `json:"risks"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return toolErr("revise: " + err.Error())
	}
	if b.sid == "" || !h.enabled() || h.asks == nil {
		return toolErr("revise: this gateway keeps no proposals")
	}
	id := h.planOf(b.agent, b.sid)
	step := h.asks.StepOf(id, a.ID)
	got, err := h.service(id).Revise(ctx, id, "agent", step, plansvc.ProposeOpts{Artifacts: a.Artifacts, Use: a.Use, Why: a.Why, TLDR: a.TLDR, Risks: a.Risks})
	if err != nil {
		return toolErr(err.Error())
	}
	h.s.syncProposals()
	d := "no visible change"
	if n := len(got.Edits); n > 0 && got.Edits[n-1].Before != nil && got.Edits[n-1].After != nil {
		if x := plansvc.FaceDiff(*got.Edits[n-1].Before, *got.Edits[n-1].After); x != "" {
			d = x
		}
	}
	return toolText(fmt.Sprintf("Step %s (proposal %s) revised in place, v%d: %s. An approval of the version before is refused.", step, got.ID, plansvc.AskVersion(got), d))
}

// withdrawTool is withdraw for session b: its step (or the proposal's id)
// dropped as withdrawn, kept so by the gateway's asks.
func (h *taskHub) withdrawTool(ctx context.Context, b mcpBinding, raw json.RawMessage) any {
	var a struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return toolErr("withdraw: " + err.Error())
	}
	if b.sid == "" || !h.enabled() || h.asks == nil {
		return toolErr("withdraw: this gateway keeps no proposals")
	}
	id := h.planOf(b.agent, b.sid)
	step := h.asks.StepOf(id, a.ID)
	e, err := h.service(id).Withdraw(ctx, h.asks, id, "agent", step, a.Reason)
	if err != nil {
		return toolErr(err.Error())
	}
	h.s.syncProposals()
	return toolText(fmt.Sprintf("Step %s (proposal %s) withdrawn: kept as withdrawn with its discussion; the person sees why.", step, e.ID))
}

// proposeTool is the propose tool for session b: its plan gets the
// proposal, the gateway's asks keep it.
func (h *taskHub) proposeTool(ctx context.Context, b mcpBinding, raw json.RawMessage) any {
	var a struct {
		Artifacts []proto.Artifact `json:"artifacts"`
		Use       string           `json:"use"`
		Why       string           `json:"why"`
		TLDR      string           `json:"tldr"`
		Risks     string           `json:"risks"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return toolErr("propose: " + err.Error())
	}
	if b.sid == "" || !h.enabled() {
		return toolErr("propose: this gateway keeps no plans (it has no home), so nothing keeps a proposal")
	}
	id := h.planOf(b.agent, b.sid)
	if h.ensureFile(id) == "" {
		return toolErr("propose: this session has no plan file")
	}
	got, err := h.service(id).Propose(ctx, id, id, plansvc.ProposeOpts{Artifacts: a.Artifacts, Use: a.Use, Why: a.Why, TLDR: a.TLDR, Risks: a.Risks})
	if err != nil {
		return toolErr(err.Error())
	}
	h.s.syncProposals() // asked of the session's clients too (proposalperm.go)
	out, _ := json.Marshal(got)
	return toolText(string(out))
}

// proposalStatusTool is proposal_status for session b.
func (h *taskHub) proposalStatusTool(b mcpBinding, raw json.RawMessage) any {
	var a struct {
		ID        string           `json:"id"`
		Artifacts []proto.Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return toolErr("proposal_status: " + err.Error())
	}
	if b.sid == "" || !h.enabled() || h.asks == nil {
		return toolErr("proposal_status: this gateway keeps no proposals")
	}
	st := h.asks.Status(h.planOf(b.agent, b.sid), a.ID, a.Artifacts)
	out, _ := json.Marshal(st)
	return toolText(string(out) + "\n" + plansvc.StatusText(st))
}

// askOwned reports whether plan id is an ask step's owner's: an owner
// whose root is the person's decision (plansvc.AskRootOf).
func (h *taskHub) askOwned(id string) bool {
	o := h.owner(id)
	if o == nil {
		return false
	}
	d, err := h.store.Load(context.Background(), id)
	return err == nil && plansvc.AskRootOf(&d.Graph, o.Root)
}
