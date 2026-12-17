package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// An ask's discussion (docs/sessions.md "Discussing an ask"; Carl
// 2026-12-16: "opening up the ask, it's controlled document and chat with
// the forked session"). dund forks the owner's conversation at the moment
// of the ask into a new session whose folder is the ask's working copy (a
// copy of the document and the images, the ask's own), and writes its
// sidecar (proto.AskForkState) before the engine starts. Such a session is
// confined here, in dun's own tool dispatch, not by the model's goodwill:
//
//   - bash runs only a plain `dunctl ask`, `dunctl plan answer`, `dunctl
//     plan show` or `dunctl help` (no pipe, no expansion: askWords); any
//     other command is refused unrun;
//   - a file write outside its folder is refused without asking (the
//     person is not asked to widen it: the working copy is the point);
//   - the direct MCP servers' tools are refused (they may write anywhere);
//   - it cannot answer the ask on its own: `dunctl plan answer` shows the
//     person what it would send, in their ask panel, and sends it only on
//     their "Send it" (a closed choice: no words of the model's count). In
//     a round dun started, or with no one to ask, it is refused.
//
// The answer goes to the owner session through dund, never to the fork.

// askForkMem is the fork's sidecar, read on first use.
type askForkMem struct {
	once sync.Once
	st   *proto.AskForkState
}

// AskForkFile is a session's ask-fork sidecar.
func AskForkFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".askfork.json"
}

// askFork is this session's ask, when it is an ask's discussion (root's).
func (h *Harness) askFork() *proto.AskForkState {
	r := h.root()
	r.askForkMem.once.Do(func() {
		if r.cfg.SessionFile == "" {
			return
		}
		b, err := os.ReadFile(AskForkFile(r.cfg.SessionFile))
		if err != nil {
			return
		}
		var st proto.AskForkState
		if json.Unmarshal(b, &st) == nil && st.Ask != "" {
			r.askForkMem.st = &st
		}
	})
	return r.askForkMem.st
}

// askForkWriteRefused is a write outside an ask fork's folder.
func askForkWriteRefused(abs string) string {
	return "ERROR: " + abs + " is outside this conversation's folder, the ask's working copy. " +
		"This conversation discusses an ask: it revises only the working copy (the files in its folder), never the owner's files. " +
		"Write the revised version here; the person sees it at once beside this chat."
}

// askForkVerbs are the dunctl verbs an ask fork's bash runs.
func askForkVerb(words []string) bool {
	if len(words) < 2 || words[0] != "dunctl" {
		return false
	}
	switch words[1] {
	case "ask", "help", "--help", "-h":
		return true
	case "plan":
		return len(words) > 2 && (words[2] == "answer" || words[2] == "show")
	}
	return false
}

const askForkBashRefused = "ERROR: not run. This conversation discusses an ask on a plan step, forked from its owner: " +
	"here bash runs only dunctl ask, dunctl plan answer and dunctl plan show, alone as the command. " +
	"Read and revise the ask's working copy (this folder) with the read and write tools."

// withAskFork confines an ask fork's calls (above): bash, the direct
// tools. Writes outside the folder are refused in fileaccess (accessOne).
func withAskFork(inner agent.ToolDispatcher, h *Harness, direct map[string]bool) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if h.askFork() == nil { // the root's: its sub-agents are confined too
			return inner(ctx, tc)
		}
		switch name := tc.Function.Name; {
		case name == "exec":
			var a struct {
				Command string `json:"command"`
				Stdin   bool   `json:"stdin"`
			}
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &a)
			if w, ok := askWords(a.Command); a.Stdin || !ok || !askForkVerb(w) {
				return llm.TextResult(askForkBashRefused), nil
			}
		case direct[name]:
			return llm.TextResult("ERROR: not run: this conversation discusses an ask and uses no MCP tools; it revises the working copy with the write tool."), nil
		}
		return inner(ctx, tc)
	}
}

// AskAnswerLink is a PeerLink that carries a fork's answer to dund.
type AskAnswerLink interface {
	AnswerAsk(ctx context.Context, a proto.PlanAnswer) (sent string, err error)
}

// askForkBrief is what an ask fork is told at its start (dund puts it at
// the end of the copied conversation, harness side text so the words stay
// one place).
func AskForkBrief(st proto.AskForkState, question string) string {
	return "[ask discussion] This is a side conversation forked from session " + st.Owner + " at its ask on step " + st.Step +
		" (\"" + question + "\"), for the person to question it, push back, or have it revised with you. " +
		"Your folder is the ask's working copy (" + st.Work + "): the document or the images the person is shown. " +
		"When they want a change, edit the file there with the write tool (for images, add or replace a variant file); they see each revision at once. " +
		"You never change the owner's files, and you do not answer the ask: the person answers it in their view. " +
		"Only when they tell you their answer in so many words, run `dunctl plan answer` with it (--approve, --reject, --choice, --pick N, --note \"…\"; a rejection's reason is its note, optional): " +
		"it shows them what would be sent and sends it only when they confirm. An outbox item is never approved here: the person approves it in their Outbox."
}

// planAnswerParams are dunctl plan answer's.
type planAnswerParams struct {
	Choice  string `json:"choice"`
	Pick    string `json:"pick"`
	Approve bool   `json:"approve"`
	Changes bool   `json:"changes"` // the old word for reject
	Reject  bool   `json:"reject"`
	Note    string `json:"note"`
}

// planAnswerFork is an ask fork's `dunctl plan answer`: the person sees
// what it would send and confirms it, or nothing is sent.
func (h *Harness) planAnswerFork(ctx context.Context, p planAnswerParams) (string, error) {
	st := h.askFork()
	if st == nil {
		return "", errors.New("dunctl plan answer is for an ask's discussion (a session forked from an ask): " +
			"elsewhere the person answers asks in their Asks, and dunctl plan ask makes one")
	}
	link, _ := h.cfg.Peers.(AskAnswerLink)
	if link == nil {
		return "", errors.New("plan answer needs dund: this session runs without it")
	}
	ask := h.askFunc()
	if ask == nil {
		return "", errors.New("no one to confirm the answer: this session runs without a person. The person answers in their view")
	}
	if h.autoRound() {
		return "", errors.New("not in this round: dun started it, not the person. Only the person's own word answers the ask; they answer it in their view")
	}
	a := proto.PlanAnswer{ID: st.Ask, Choice: strings.TrimSpace(p.Choice), Note: strings.TrimSpace(p.Note), Dry: true}
	p.Changes = p.Changes || p.Reject
	switch {
	case p.Approve && p.Changes:
		return "", errors.New("--approve or --reject, not both")
	case p.Approve:
		t := true
		a.Approve = &t
	case p.Changes:
		f := false
		a.Approve = &f
	}
	if s := strings.TrimSpace(p.Pick); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return "", errors.New("--pick: the image's number, 1 for the first")
		}
		n--
		a.Pick = &n
	}
	preview, err := link.AnswerAsk(ctx, a)
	if err != nil {
		return "", err
	}
	const send, keep = "Send it", "Don't send"
	got, err := ask(WithAskExtra(ctx, AskExtra{Details: []string{"to the owner session, which carries on with it", "nothing is sent; the ask stays open"}}),
		"Send this answer to the owner? "+preview, []string{send, keep}, false, true, []string{send})
	if err != nil || strings.TrimSpace(got) != send {
		return "Not sent: the person did not confirm it. The ask stays open; they may answer it in their view.", nil
	}
	a.Dry = false
	sent, err := link.AnswerAsk(ctx, a)
	if err != nil {
		return "", err
	}
	return "Sent, on the person's word: " + sent + ". The ask is closed; this conversation stays open, but nothing here answers it now.", nil
}

// planAnswerHandler is the socket's plan.answer.
func (h *Harness) planAnswerHandler(ctx context.Context, raw json.RawMessage) (string, error) {
	var p planAnswerParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return "", err
		}
	}
	return h.planAnswerFork(ctx, p)
}
