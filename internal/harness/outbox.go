package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The outbox in dun's own engine (docs/dun-acp.md "Outbox",
// docs/sessions.md "The outbox"; internal/outbox). A toggle, fixed when
// the session starts (Config.Outbox, SessionMeta.Outbox): on, the system
// prompt has the outbox section and every MCP call the engine makes, the
// model's direct tools (mCPDispatch) and `dunctl mcp call` (mcpxBackend),
// passes the same publish gate the gateway runs on an ACP agent's calls.
// Off, neither: a call goes on with the item's id (if any) taken out.
//
// The approvals are the session's own record (<plan dir>/outbox.json):
// the gateway approves an item in the desk (acpgw outbox.go), and its
// answer reaches the engine as the control plan-answer carrying the
// approval (proto.PlanAnswerCtl.Outbox), which the engine keeps here.
// The gate then checks the call against it as the gateway's does: the
// item's id in the call's _outbox argument (taken out before the call
// goes on), a text item's text, a draft's link and version, and one
// publish per approval.

// outboxMem is the root's gate, opened on first use.
type outboxMem struct {
	once sync.Once
	gate *outbox.Gate
}

// outboxName is the record's file in the session's plan dir.
const outboxName = "outbox.json"

// outboxOn: the outbox is on for the session (the root's setting: a
// sub-agent is under its parent's).
func (h *Harness) outboxOn() bool { return h.root().cfg.Outbox }

// outboxGate is the session's gate: the rules and the session's record.
func (h *Harness) outboxGate() *outbox.Gate {
	r := h.root()
	r.outbox.once.Do(func() {
		r.outbox.gate = &outbox.Gate{Rules: outbox.Defaults(), Store: outbox.Open(filepath.Join(r.planDir(), outboxName))}
	})
	return r.outbox.gate
}

// outboxRecord keeps an approval the answer carried: usable by the next
// publishing call that matches it, once.
func (h *Harness) outboxRecord(a *proto.OutboxApproved) {
	if a == nil || strings.TrimSpace(a.ID) == "" {
		return
	}
	h.outboxGate().Store.Record(outbox.Approval{ID: a.ID, Session: h.root().SessionID(), OutboxItem: a.OutboxItem, Rev: a.Rev})
}

// outboxSection is the system prompt's outbox part: "" while it is off;
// a sub-agent's one line (it writes no asks, so it publishes nothing);
// else the rule in $DUN_PLAN's words, with an owner's line for an owner.
func (h *Harness) outboxSection() string {
	if !h.outboxOn() {
		return ""
	}
	if h.isChild() {
		return plansvc.OutboxChildLine
	}
	return "\n\n" + plansvc.DunctlWords.Replace(plansvc.OutboxSection(h.ownerSection() != ""))
}

// outboxMarks are server id's outbox marks (its mcp entry's "outbox";
// a child's specs are its parent's, its own instances among them).
func (h *Harness) outboxMarks(id string) outbox.Marked {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	for _, s := range h.specs {
		if s.ID == id {
			return outbox.Marked(s.Outbox)
		}
	}
	return nil
}

// outboxCheck is a call of tool on server at the gate: the arguments to
// send (the item's id taken out), done (called once the call went: sent,
// it did without a tool error), and either refusal, the reply the model
// gets in place of the call, or nudge, a line added to the call's
// result (a tool that reads as publishing that no rule gates).
func (h *Harness) outboxCheck(ctx context.Context, server, tool string, args map[string]any) (fwd map[string]any, done func(sent bool), refusal, nudge string) {
	none := func(bool) {}
	if !h.outboxOn() || mcpserver.IsBuiltin(server) {
		return outbox.Strip(args), none, "", ""
	}
	g := h.outboxGate()
	marks := h.outboxMarks(server)
	read := func(ctx context.Context, t string, a map[string]any) (json.RawMessage, []string, error) {
		res, err := h.mcpxOwner(server).mgrFor(server).CallToolRaw(ctx, server, t, a)
		if err != nil {
			return nil, nil, err
		}
		var texts []string
		for _, c := range res.Content {
			if c.Type == "text" {
				texts = append(texts, c.Text)
			}
		}
		if res.IsError {
			return nil, nil, errors.New(strings.Join(texts, " "))
		}
		return res.StructuredContent, texts, nil
	}
	fwd, done, err := g.Check(ctx, server, tool, args, marks, read)
	if err != nil {
		log.Printf("dun: outbox: refused %s %s: %v", server, tool, err)
		return nil, nil, err.Error(), ""
	}
	return fwd, done, "", g.Nudge(server, tool, fwd, marks)
}

// gatedCaller is a toolCaller with the publish gate in front.
type gatedCaller struct {
	h     *Harness
	inner toolCaller
}

func (c gatedCaller) CallTool(ctx context.Context, serverID, toolName string, args map[string]any) (string, error) {
	fwd, done, refusal, nudge := c.h.outboxCheck(ctx, serverID, toolName, args)
	if refusal != "" {
		return "", errors.New(refusal)
	}
	out, err := c.inner.CallTool(ctx, serverID, toolName, fwd)
	done(err == nil)
	if err == nil && nudge != "" {
		out += "\n\n" + nudge
	}
	return out, err
}

// OutboxFor is the session's outbox setting, kept in its meta: a new
// session (no history yet) takes want; one with history keeps the one it
// started under (note says so when asked named another). A meta from
// before the toggle records want.
func OutboxFor(root, id, sessionFile string, want, asked bool) (on bool, note string, err error) {
	meta := LoadSessionMeta(root, id)
	if !sessionHasHistory(sessionFile) || meta.Outbox == nil {
		if meta.Outbox == nil || *meta.Outbox != want {
			meta.Outbox = &want
			return want, "", SaveSessionMeta(root, id, meta)
		}
		return want, "", nil
	}
	kept := *meta.Outbox
	if asked && want != kept {
		note = fmt.Sprintf("this session runs with the outbox %s, fixed when it started; --outbox %s is not applied", outbox.Word(kept), outbox.Word(want))
	}
	return kept, note, nil
}

// OutboxWanted resolves the outbox setting. Order: --outbox, DUN_OUTBOX,
// config.json's outbox (the person's), then off (a new install's
// default). A session the gateway starts is given its setting (_meta.dun
// .outbox, its own default when the desk names none). asked is true for
// the flag and the env var.
func OutboxWanted(flagSet bool, flagVal, envVal string, configured *bool) (on, asked bool, err error) {
	switch {
	case flagSet:
		v, ok := outbox.Parse(flagVal)
		if !ok {
			return false, true, fmt.Errorf("--outbox %q: on or off", flagVal)
		}
		return v, true, nil
	case strings.TrimSpace(envVal) != "":
		v, ok := outbox.Parse(envVal)
		if !ok {
			return false, true, fmt.Errorf("DUN_OUTBOX %q: on or off", envVal)
		}
		return v, true, nil
	}
	return outbox.Default(configured, ""), false, nil
}

// OutboxConfigured is config.json's outbox key (nil: unset).
func OutboxConfigured() *bool {
	return dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Outbox
}
