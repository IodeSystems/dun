package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// A step's critic (docs/product.md F21; docs/plan-format.md "review";
// docs/sessions.md "A step's critic"; docs/notes/complete-ask-and-critic.md).
// A step with review: critic: once its child reports and its done-when
// check passed, the report is held and a critic is spawned, a session of
// its own by the one spawn request (no Step: SpawnedBy this session). It
// gets the step's title, done when, files and the diff of what the run
// changed, and the checklist; never the child's report. Its reply ends
// with a verdict:
//
//   - pass: the held report goes on (stepJoin) with "critic: pass";
//   - findings: the step's child gets them as its next brief and works
//     again; its next report is checked and reviewed again. After
//     criticReopens reopens, the next findings go to the parent with the
//     report;
//   - no verdict, or no critic started: the report goes to the parent
//     with why.
//
// A running critic counts in kidsRunning, so against agents.max, and
// holds ChildrenRunning up until it answers.

// criticReopens is how many times a critic's findings send the step's
// child back before the next findings go to the parent.
const criticReopens = 2

// criticDiffMax caps the diff a critic's brief carries, in bytes.
const criticDiffMax = 48 << 10

// criticChecklist is what a critic checks the change against.
const criticChecklist = `1. Correctness against the step's done when: does the change do what it says, every case?
2. Can it hang or deadlock: a wait with no end, a lock held across a call, a channel nobody closes?
3. Can work escape a stop, a cap or a grant: a goroutine, a job or a child that outlives a stop; a limit or a permission it goes around?
4. Data lost or duplicated: a write that can be lost, done twice, or left half done?
5. What the person sees changed: a word, a screen, an error, a default?
6. The tests that prove it: does a test fail without the change and pass with it; does one wait on time instead of an event?`

// criticVerdictForm is how a critic ends its reply.
const criticVerdictForm = `End your reply with exactly one of these, as its last lines:

VERDICT: pass

VERDICT: findings
- <file:line or symbol> | <the sequence that fails: inputs, order, what happens> | <the fix>
(one line per finding)

Report only what you can show from the change and the code; a finding names its failing sequence. Change no file.`

// criticRun is a critic at work on a step's report, by its session id.
type criticRun struct {
	step    string
	name    string
	kid     *stepKid
	round   int
	rep     proto.StepReport
	reply   string
	changed []string
	pre     *doneCheck
}

// criticStart holds step's report and spawns its critic when the step is
// for review: held when the report is held (the critic's verdict resumes
// it); else verdict is the line to join it with ("" not for review).
func (r *Harness) criticStart(step string, k *stepKid, rep proto.StepReport, reply string, changed []string, pre *doneCheck) (held bool, verdict string) {
	n := r.currentPlan().Get(step)
	if n == nil || !planfile.Reviewed(n) {
		return false, ""
	}
	r.control.mu.Lock()
	k.reviews++
	round := k.reviews
	r.control.mu.Unlock()
	link, _ := r.cfg.Peers.(PlanOwnerLink)
	why := ""
	if link == nil {
		why = "this session runs without dund, which starts a critic"
	} else if r.noSpawn() {
		why = r.spawnRefusal()
	}
	var got PlanSpawned
	if why == "" {
		b := 0.0
		var err error
		got, err = link.SpawnOwner(context.Background(), PlanSpawnRequest{Brief: r.criticBrief(n, changed) + RulesNoticeIn(r.Workspace()),
			Folder: r.Workspace(), Budget: &b})
		if err != nil {
			why = err.Error()
		}
	}
	if why != "" {
		r.setCritic(step, "no critic: "+why)
		return false, "critic: none started (" + why + "): check the change yourself before you close the step."
	}
	r.control.mu.Lock()
	if r.control.critics == nil {
		r.control.critics = map[string]*criticRun{}
	}
	r.control.critics[got.ID] = &criticRun{step: step, name: nameOr(got.Name, got.ID), kid: k, round: round, rep: rep, reply: reply, changed: changed, pre: pre}
	r.control.mu.Unlock()
	r.setCritic(step, fmt.Sprintf("reviewing (round %d)", round))
	return true, ""
}

// criticBrief is a critic's brief: the step, the change, the checklist.
// Never the child's report.
func (r *Harness) criticBrief(n *taskgraph.Node, changed []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a critic. Review a change made for one plan step, before the step closes. You get the step and the change, not the author's account: judge the change itself.\n\n")
	fmt.Fprintf(&b, "Step %s: %s\nDone when: %s\n", n.ID, n.Title, n.DoneWhen)
	if fs := planfile.Files(n); len(fs) > 0 {
		fmt.Fprintf(&b, "Files it may change: %s\n", strings.Join(fs, ", "))
	}
	if len(changed) > 0 {
		fmt.Fprintf(&b, "Files it changed: %s\n", strings.Join(changed, ", "))
	} else {
		b.WriteString("Files it changed: none named; read the working tree (git status, git diff).\n")
	}
	b.WriteString("\nThe change:\n\n```diff\n" + r.changeDiff(changed) + "\n```\n\nCheck it against:\n" + criticChecklist + "\n\n" + criticVerdictForm + "\n")
	return b.String()
}

// changeDiff is the diff of the files changed in the workspace: git's
// against HEAD, an untracked file whole; capped at criticDiffMax.
func (r *Harness) changeDiff(changed []string) string {
	ws := r.Workspace()
	if len(changed) == 0 {
		return "(no files named)"
	}
	var b strings.Builder
	args := append([]string{"-C", ws, "diff", "--no-color", "HEAD", "--"}, changed...)
	if out, err := exec.Command("git", args...).Output(); err == nil {
		b.Write(out)
	}
	tracked := map[string]bool{}
	if out, err := exec.Command("git", append([]string{"-C", ws, "ls-files", "--"}, changed...)...).Output(); err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			tracked[strings.TrimSpace(l)] = true
		}
	}
	for _, f := range changed {
		if tracked[f] {
			continue
		}
		body, err := os.ReadFile(filepath.Join(ws, f))
		if err != nil {
			fmt.Fprintf(&b, "--- %s: not readable (%v)\n", f, err)
			continue
		}
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s (new, or no git)\n%s\n", f, body)
	}
	s := b.String()
	if len(s) > criticDiffMax {
		s = s[:criticDiffMax] + "\n… (cut at 48 KiB: read the rest in the files)"
	}
	if strings.TrimSpace(s) == "" {
		return "(no difference against HEAD in the files named)"
	}
	return s
}

// setCritic writes step's verdict line (critic:, dun's) for its row.
func (r *Harness) setCritic(step, line string) {
	_ = r.planEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(step); n != nil {
			planfile.SetMeta(n, planfile.MetaCritic, line)
		}
		return nil
	})
	r.settlePlan()
}

// criticVerdict is a critic's reply read: pass, or its findings (one line
// each); ok false when it has no verdict.
func criticVerdict(reply string) (pass bool, findings []string, ok bool) {
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	at := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lines[i])), "VERDICT:") {
			at = i
			break
		}
	}
	if at < 0 {
		return false, nil, false
	}
	v := strings.ToLower(strings.TrimSpace(strings.TrimSpace(lines[at])[len("VERDICT:"):]))
	switch {
	case strings.HasPrefix(v, "pass"):
		return true, nil, true
	case strings.HasPrefix(v, "finding"):
		for _, l := range lines[at+1:] {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") {
				findings = append(findings, strings.TrimSpace(l[2:]))
			}
		}
		if len(findings) == 0 {
			return false, nil, false
		}
		return false, findings, true
	}
	return false, nil, false
}

// criticReported takes a critic's settle message ("<name> finished: …"):
// true when from is a critic of this session's (the model does not read it
// as a plain message).
func (r *Harness) criticReported(from, text string) bool {
	r.control.mu.Lock()
	c := r.control.critics[from]
	delete(r.control.critics, from)
	same := c != nil && r.control.steps[c.step] == c.kid
	if c != nil && same {
		r.control.joining++ // the report's notice is to come
	}
	r.control.mu.Unlock()
	if c == nil {
		return false
	}
	if !same { // the step moved on (closed, dropped, sent back by hand): the verdict is moot
		r.AsideWith(fmt.Sprintf("[critic] %s answered on step %s after the step moved on; its verdict is not used", c.name, c.step), AsideOpts{Key: "critic-moot", Tag: "agents"})
		return true
	}
	reply := text
	if _, rest, ok := strings.Cut(text, " finished: "); ok {
		reply = rest
	}
	if !r.bg.Go(func() {
		defer RecoverSide("critic")
		defer func() {
			r.control.mu.Lock()
			r.control.joining--
			r.control.mu.Unlock()
		}()
		r.criticDone(c, reply)
	}) {
		r.control.mu.Lock()
		r.control.joining--
		r.control.mu.Unlock()
	}
	return true
}

// criticDone acts on a critic's verdict on c's held report.
func (r *Harness) criticDone(c *criticRun, reply string) {
	pass, findings, ok := criticVerdict(reply)
	switch {
	case !ok:
		r.setCritic(c.step, fmt.Sprintf("no verdict (round %d)", c.round))
		r.stepJoin(c.step, c.kid, c.rep, c.reply, c.changed, c.pre,
			fmt.Sprintf("critic: %s gave no verdict (round %d); its words:\n%s\nCheck the change yourself before you close the step.", c.name, c.round, oneLineTail(reply, 2000)))
	case pass:
		r.setCritic(c.step, fmt.Sprintf("pass (round %d)", c.round))
		r.stepJoin(c.step, c.kid, c.rep, c.reply, c.changed, c.pre, fmt.Sprintf("critic: pass (round %d, %s).", c.round, c.name))
	case c.round <= criticReopens:
		r.setCritic(c.step, fmt.Sprintf("%d %s, sent back (round %d)", len(findings), plural(len(findings), "finding", "findings"), c.round))
		r.control.mu.Lock()
		c.kid.running = true
		r.control.mu.Unlock()
		if !r.msgChild(c.kid, criticBack(c.step, findings)) {
			r.control.mu.Lock()
			c.kid.running = false
			r.control.mu.Unlock()
			r.stepJoin(c.step, c.kid, c.rep, c.reply, c.changed, c.pre, "critic: findings, and the child was not told:\n- "+strings.Join(findings, "\n- "))
		}
	default:
		r.setCritic(c.step, fmt.Sprintf("%d %s after %d rounds: yours to decide", len(findings), plural(len(findings), "finding", "findings"), c.round))
		r.stepJoin(c.step, c.kid, c.rep, c.reply, c.changed, c.pre,
			fmt.Sprintf("critic: findings in %d rounds (the child was sent back %d times). Its findings now:\n- %s\nDecide: close the step, send it back ([ ] with reason:), or drop it.",
				c.round, criticReopens, strings.Join(findings, "\n- ")))
	}
}

// criticBack is the brief a critic's findings send the step's child.
func criticBack(step string, findings []string) string {
	return fmt.Sprintf("[dun] A critic reviewed your change for step %s and found:\n- %s\n\n"+
		"Fix each one, or say in your report why it is not a problem. Then finish again: your next report is checked and reviewed again.", step, strings.Join(findings, "\n- "))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
