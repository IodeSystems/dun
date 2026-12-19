package acpgw

// A review's proposal, and its submission (docs/dun-acp.md "The session
// review"; Carl 2026-12-18: "how do I submit those reviews?"). A review
// that found something delivers one proposal to Waiting on you: an approve
// ask in /plans whose artifacts are its numbered items. One that found
// nothing delivers none. The record is the gateway's
// (<home>/reviews/proposals.json, state), and the answer comes only by the
// one answer path, POST /plans/answer, with the items approved by number:
//
//	{id: "review:…", approve: true, items?: [1, 3]}   (no items: all)
//	{id: "review:…", reject: true, note?}
//
// Nothing is filed or applied before. Text in the review (an "approved"
// in an item) is only text: it is never read as an answer. On approval:
//
//   - harness items are reported by the person through Report a bug
//     (Carl 2026-12-18: "wire this up to the report issue", "offer the
//     user to review and submit the friction report"): the desk opens its
//     form prefilled with the items ticked, the person edits and sends it
//     to the server that served the desk (internal/bugreport: its scrub,
//     redaction and rate limits), and only then answers here with the
//     report's ref, {..., report: {issue, url?}}. The gateway sends
//     nothing itself and runs no command; the ref is kept on each item
//     approved and in the harness log. With no tracker the desk offers
//     Copy, and the proposal stays open;
//   - project items are filed in the project's tracker when it names one
//     (.dun/session-review.json's tracker, the same template), else applied
//     on a review/<name> branch by a session of the reviewed agent in the
//     folder, which may write there.
//
// Each item's outcome (the report's issue; the project tracker's last line;
// the branch) is kept on the item, and its log gets a line saying it. Discuss
// starts a session about the review, beside the proposal: it can read and
// talk, and approves nothing.
//
//	GET  /reviews          {proposals: [...]}, newest first
//	POST /reviews/discuss  {id} → {agent, sessionId, cwd, title}

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
)

const reviewPrefix = "review:"

func isReviewID(id string) bool { return strings.HasPrefix(id, reviewPrefix) }

// The proposal's states.
const (
	propPending   = "pending"
	propSubmitted = "submitted" // approved (all or some), and submitted
	propRejected  = "rejected"
)

// reviewProposal is one review's proposal and what came of it.
type reviewProposal struct {
	ID         string       `json:"id"`
	Kind       string       `json:"kind"` // harness, project
	Agent      string       `json:"agent"`
	Session    string       `json:"session"` // the reviewed session's id
	Title      string       `json:"title"`   // its name
	Cwd        string       `json:"cwd"`
	Transcript string       `json:"transcript,omitempty"`
	TaskKind   string       `json:"taskKind,omitempty"`
	Summary    string       `json:"summary,omitempty"`
	Items      []reviewItem `json:"items"`
	At         time.Time    `json:"at"`
	State      string       `json:"state"`
	Note       string       `json:"note,omitempty"`
	Branch     string       `json:"branch,omitempty"`  // project items applied: the branch
	Applier    string       `json:"applier,omitempty"` // and the session applying them
	Discuss    string       `json:"discuss,omitempty"` // the discussion's session id
	Answered   time.Time    `json:"answered,omitzero"`
}

type reviewPropsFile struct {
	Proposals []reviewProposal `json:"proposals"`
}

// propStore keeps <home>/reviews/proposals.json.
type propStore struct {
	home func() string
	mu   sync.Mutex
	f    *reviewPropsFile
}

func (t *propStore) path() string {
	if t.home() == "" {
		return ""
	}
	return filepath.Join(t.home(), "reviews", "proposals.json")
}

func (t *propStore) loadLocked() {
	if t.f != nil {
		return
	}
	t.f = &reviewPropsFile{}
	if p := t.path(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, t.f)
		}
	}
}

func (t *propStore) saveLocked() {
	p := t.path()
	if p == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	b, _ := json.MarshalIndent(t.f, "", "  ")
	tmp := p + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
}

func (t *propStore) add(p reviewProposal) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	t.f.Proposals = append(t.f.Proposals, p)
	t.saveLocked()
}

// all is every proposal, newest first.
func (t *propStore) all() []reviewProposal {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	out := slices.Clone(t.f.Proposals)
	slices.Reverse(out)
	return out
}

// get is proposal id.
func (t *propStore) get(id string) (reviewProposal, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	for _, p := range t.f.Proposals {
		if p.ID == id {
			return p, true
		}
	}
	return reviewProposal{}, false
}

// update changes proposal id by f and keeps it; false when there is none.
func (t *propStore) update(id string, f func(p *reviewProposal) error) (reviewProposal, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	for i := range t.f.Proposals {
		if t.f.Proposals[i].ID == id {
			if err := f(&t.f.Proposals[i]); err != nil {
				return t.f.Proposals[i], err
			}
			t.saveLocked()
			return t.f.Proposals[i], nil
		}
	}
	return reviewProposal{}, errNoReview
}

var errNoReview = errors.New("no such review proposal")

// forget drops the proposals of session (agent, sid) (a delete).
func (t *propStore) forget(agent, sid string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	n := len(t.f.Proposals)
	t.f.Proposals = slices.DeleteFunc(t.f.Proposals, func(p reviewProposal) bool { return p.Agent == agent && p.Session == sid })
	if len(t.f.Proposals) != n {
		t.saveLocked()
	}
}

func newReviewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return reviewPrefix + hex.EncodeToString(b)
}

// deliver keeps review r's items as a proposal pending the person; none
// when it found nothing.
func (h *reviewHub) deliver(r *reviewRun, transcript, taskKind, summary string, items []reviewItem) {
	if len(items) == 0 {
		return
	}
	h.props.add(reviewProposal{ID: newReviewID(), Kind: r.Kind, Agent: r.Agent, Session: r.SessionID, Title: r.Title, Cwd: r.Cwd,
		Transcript: transcript, TaskKind: taskKind, Summary: summary, Items: items, At: time.Now().UTC(), State: propPending})
}

// ---- in /plans

// reviewAsk is what an ask row says of a review's proposal.
type reviewAsk struct {
	Kind     string            `json:"kind"`
	Of       string            `json:"of"` // the reviewed session's name
	TaskKind string            `json:"taskKind,omitempty"`
	Items    []reviewItemTitle `json:"items"`
}

// reviewAsk is what an ask row says of a review's proposal: for a harness
// review, each item's text, sort, cost and recurrence too, which the desk
// prefills its report with, and the task's kind.
type reviewItemTitle struct {
	N      int    `json:"n"`
	Title  string `json:"title"`
	Body   string `json:"body,omitempty"`
	Sort   string `json:"sort,omitempty"`
	Cost   string `json:"cost,omitempty"`
	Recurs bool   `json:"recurs,omitempty"`
}

// reviewAsks is the pending proposals as /plans' ask rows.
func (s *Server) reviewAsks() []askRow {
	var out []askRow
	for _, p := range s.reviews.props.all() {
		if p.State != propPending {
			continue
		}
		row := askRow{ID: p.ID, Session: p.ID, Kind: "approve", At: p.At.Format(time.RFC3339), Why: p.Summary,
			planSession: planSession{Agent: p.Agent, SessionID: p.Discuss, Name: reviewKindName(p.Kind) + ": " + p.Title, Cwd: p.Cwd},
			Goal:        reviewKindName(p.Kind) + " of “" + p.Title + "”"}
		ra := &reviewAsk{Kind: p.Kind, Of: p.Title}
		for _, it := range p.Items {
			name := fmt.Sprintf("%d. %s", it.N, it.Title)
			text := cmpOr(it.Body, it.Title)
			if p.Kind == reviewHarness {
				text = itemCostLine(it) + "\n\n" + text
			}
			row.Artifacts = append(row.Artifacts, artifactRow{Label: name, Name: name, Text: text})
			ra.Items = append(ra.Items, reviewItemTitle{N: it.N, Title: it.Title, Body: it.Body, Sort: it.Sort, Cost: it.Cost, Recurs: it.Recurs})
		}
		if p.Kind == reviewHarness {
			ra.TaskKind = p.TaskKind
		}
		row.Use = s.reviews.useText(p)
		row.Question = fmt.Sprintf("Approve the items to submit: %s.", row.Use)
		if p.Kind == reviewHarness {
			row.Question = "Report the items ticked: " + row.Use + "."
		}
		row.Review = ra
		out = append(out, row)
	}
	return out
}

// useText is what approving p's items does, in a few words.
func (h *reviewHub) useText(p reviewProposal) string {
	if p.Kind == reviewHarness {
		return "you read the report, edit it if you like, and send it with Report a bug"
	}
	if t, _ := projectTracker(p.Cwd); t != nil {
		return "filed in the project's tracker (" + strings.Join(t.Command[:min(3, len(t.Command))], " ") + " …)"
	}
	return "applied on a new branch, " + reviewBranch(p) + ", by a session in " + p.Cwd
}

// ---- the answer

// reviewAnswer is POST /plans/answer's body for a review's proposal.
type reviewAnswer struct {
	ID      string `json:"id"`
	Approve *bool  `json:"approve,omitempty"`
	Items   []int  `json:"items,omitempty"`
	Reject  bool   `json:"reject,omitempty"`
	Note    string `json:"note,omitempty"`
	// Report is a harness review's: the report the person sent through
	// Report a bug, which approves the items.
	Report *reviewReport `json:"report,omitempty"`
}

// reviewReport is a report's ref as /debug/report answered it.
type reviewReport struct {
	Issue string `json:"issue"`
	URL   string `json:"url,omitempty"`
}

// itemCostLine is a harness item's sort, cost and recurrence, in words.
func itemCostLine(it reviewItem) string {
	s := "Friction"
	if it.Sort == sortDefect {
		s = "Defect"
	}
	s += ". Cost: " + cmpOr(it.Cost, "not given") + "."
	if it.Recurs {
		s += " Recurs: in the harness log from earlier reviews."
	} else {
		s += " First seen."
	}
	return s
}

// answerReview takes the person's answer to a review's proposal: what was
// done, in words.
func (s *Server) answerReview(b reviewAnswer) (string, error) {
	h := s.reviews
	approve := b.Approve != nil && *b.Approve
	if approve == b.Reject {
		return "", errors.New("approve (with items, or all) or reject")
	}
	if approve && b.Report != nil {
		b.Report.Issue, b.Report.URL = oneLine(b.Report.Issue, 200), oneLine(b.Report.URL, 500)
	}
	var reported *reviewReport
	p, err := h.props.update(b.ID, func(p *reviewProposal) error {
		if p.State != propPending {
			return errNoReview // answered already
		}
		if p.Kind == reviewHarness && !b.Reject {
			// Approved by the report the person sent, and only by it.
			if b.Report == nil || b.Report.Issue == "" {
				return errors.New("a harness review's items are approved by reporting them (Report a bug): the answer carries the report")
			}
			reported = b.Report
		}
		p.Answered = time.Now().UTC()
		if b.Reject {
			p.State, p.Note = propRejected, oneLine(b.Note, 500)
			return nil
		}
		want := b.Items
		if len(want) == 0 {
			for _, it := range p.Items {
				want = append(want, it.N)
			}
		}
		for _, n := range want {
			if n < 1 || n > len(p.Items) {
				return fmt.Errorf("item %d: the review has items 1 to %d", n, len(p.Items))
			}
		}
		for i := range p.Items {
			p.Items[i].Approved = slices.Contains(want, p.Items[i].N)
			if p.Items[i].Approved && reported != nil {
				p.Items[i].Outcome, p.Items[i].Link = reported.Issue, reported.URL
			}
		}
		p.State = propSubmitted
		if p.Kind == reviewProject {
			if t, _ := projectTracker(p.Cwd); t == nil {
				p.Branch = reviewBranch(*p)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if h.ctx.Err() != nil {
		return "", errors.New("the gateway is stopping")
	}
	if b.Reject {
		h.appendLog(p.Kind, p.Cwd, fmt.Sprintf("%s | %s | rejected | %s", time.Now().UTC().Format("2006-01-02"), cmpOr(p.TaskKind, "unknown"), cmpOr(p.Note, "no reason")))
		return fmt.Sprintf("Rejected the %s.", strings.ToLower(reviewKindName(p.Kind))), nil
	}
	var ns []string
	for _, it := range p.Items {
		if it.Approved {
			ns = append(ns, fmt.Sprint(it.N))
		}
	}
	if reported != nil {
		ref := cmpOr(strings.TrimSpace(reported.Issue+" "+reported.URL), reported.Issue)
		day := time.Now().UTC().Format("2006-01-02")
		for _, it := range p.Items {
			if it.Approved {
				h.appendLog(p.Kind, p.Cwd, fmt.Sprintf("%s | %s | reported | %d. %s -> %s", day, cmpOr(p.TaskKind, "unknown"), it.N, it.Title, ref))
			}
		}
		h.phase("submitted", &reviewRun{Key: p.ID, Kind: p.Kind, Agent: p.Agent, SessionID: p.Session, Title: p.Title, Cwd: p.Cwd})
		return fmt.Sprintf("Reported %s as %s.", strings.Join(ns, ", "), reported.Issue), nil
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.submit(p)
	}()
	return fmt.Sprintf("Approved %s: %s.", strings.Join(ns, ", "), h.useText(p)), nil
}

// ---- submitting

// submit files or applies p's approved project items, keeping each
// outcome. (A harness review's were reported by the person: answerReview.)
func (h *reviewHub) submit(p reviewProposal) {
	defer h.phase("submitted", &reviewRun{Key: p.ID, Kind: p.Kind, Agent: p.Agent, SessionID: p.Session, Title: p.Title, Cwd: p.Cwd})
	var tracker *dunconfig.TrackerCommand
	dir := ""
	if t, root := projectTracker(p.Cwd); t != nil {
		tracker, dir = t, t.Dir
		if dir == "" || !filepath.IsAbs(expandHome(dir)) {
			dir = filepath.Join(root, dir)
		}
	}
	day := time.Now().UTC().Format("2006-01-02")
	if tracker == nil {
		h.apply(p, day)
		return
	}
	for _, it := range p.Items {
		if !it.Approved {
			continue
		}
		out, err := h.file(*tracker, dir, it, p)
		_, _ = h.props.update(p.ID, func(q *reviewProposal) error {
			for i := range q.Items {
				if q.Items[i].N == it.N {
					q.Items[i].Outcome = out
					if err != nil {
						q.Items[i].Error = err.Error()
					}
				}
			}
			return nil
		})
		res := out
		if err != nil {
			res = "failed: " + err.Error()
		}
		h.appendLog(p.Kind, p.Cwd, fmt.Sprintf("%s | %s | filed | %d. %s -> %s", day, cmpOr(p.TaskKind, "unknown"), it.N, it.Title, res))
	}
}

// fileTimeout bounds one tracker command.
var fileTimeout = 2 * time.Minute

// file files item it by the tracker command t, in dir: the last line it
// printed.
func (h *reviewHub) file(t dunconfig.TrackerCommand, dir string, it reviewItem, p reviewProposal) (string, error) {
	body := it.Body
	if body == "" {
		body = it.Title
	}
	body += "\n\nFrom a " + strings.ToLower(reviewKindName(p.Kind)) + " of a dun session (" + cmpOr(p.TaskKind, "a task") + "), approved by the person."
	f, err := os.CreateTemp("", "dun-review-*.md")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, _ = f.WriteString(body + "\n")
	_ = f.Close()
	args := make([]string, len(t.Command))
	for i, x := range t.Command {
		x = strings.ReplaceAll(x, "{title}", it.Title)
		x = strings.ReplaceAll(x, "{body_file}", f.Name())
		args[i] = strings.ReplaceAll(x, "{body}", body)
	}
	ctx, cancel := context.WithTimeout(h.ctx, fileTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = expandHome(dir)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	last := outcomeLine(out.String())
	if err != nil {
		return last, fmt.Errorf("%s: %v %s", args[0], err, oneLine(outcomeLine(errb.String()), 300))
	}
	return last, nil
}

func outcomeLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return oneLine(ls[len(ls)-1], 300)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// projectTracker is the tracker a project names in .dun/session-review.json
// ({"tracker": {"command": [...], "dir": "..."}}), the nearest folder up
// from cwd, and that folder; nil when none does.
func projectTracker(cwd string) (*dunconfig.TrackerCommand, string) {
	var got *dunconfig.TrackerCommand
	_, root := nearestText(filepath.Clean(cwd), string(filepath.Separator), func(d string) (string, string) {
		b, err := readHead(filepath.Join(d, ".dun", "session-review.json"), 1<<20)
		if err != nil {
			return "", ""
		}
		var f struct {
			Tracker *dunconfig.TrackerCommand `json:"tracker"`
		}
		if json.Unmarshal(b, &f) != nil || f.Tracker == nil || len(f.Tracker.Command) == 0 {
			return "", ""
		}
		got = f.Tracker
		return d, d
	})
	if got == nil {
		return nil, ""
	}
	return got, root
}

var branchSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

// reviewBranch is the branch p's project items are applied on.
func reviewBranch(p reviewProposal) string {
	slug := strings.Trim(branchSlugRE.ReplaceAllString(strings.ToLower(p.Title), "-"), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if slug == "" {
		slug = "session"
	}
	return "review/" + slug + "-" + p.At.UTC().Format("20060102")
}

// apply has p's approved project items applied on its branch, by a session
// of the reviewed agent in its folder.
func (h *reviewHub) apply(p reviewProposal, day string) {
	s := h.s
	fail := func(err error) {
		s.Logf("dun-acp: review %s: apply: %v", p.ID, err)
		_, _ = h.props.update(p.ID, func(q *reviewProposal) error {
			for i := range q.Items {
				if q.Items[i].Approved {
					q.Items[i].Error = err.Error()
				}
			}
			return nil
		})
		h.appendLog(p.Kind, p.Cwd, fmt.Sprintf("%s | %s | apply failed | %v", day, cmpOr(p.TaskKind, "unknown"), err))
	}
	a := s.agent(p.Agent)
	if a == nil {
		fail(fmt.Errorf("no agent %s", p.Agent))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Apply these approved items of the project review of the session %q, in this folder (%s).\n\n", p.Title, p.Cwd)
	fmt.Fprintf(&b, "First make a new git branch from the current HEAD: git switch -c %s. Make the changes there and commit them, one commit per item; do not push or merge, and leave the branch checked out.\n\n", p.Branch)
	var titles []string
	for _, it := range p.Items {
		if it.Approved {
			fmt.Fprintf(&b, "%d. %s\n%s\n\n", it.N, it.Title, it.Body)
			titles = append(titles, fmt.Sprintf("%d. %s", it.N, it.Title))
		}
	}
	if p.Transcript != "" {
		fmt.Fprintf(&b, "The reviewed session's transcript, if you need it: %s\n", p.Transcript)
	}
	head := fmt.Sprintf("[Apply a session review (approved by the person), from dun-acp: the project review of %q.]", p.Title)
	title := titleOfArg("Apply review: " + p.Title)
	ctx, cancel := context.WithTimeout(h.ctx, initTimeout+10*time.Second)
	defer cancel()
	sid, err := a.startPrompted(ctx, p.Cwd, []json.RawMessage{instrPromptBlock("review", p.Title, "", head, b.String())}, func(sid string) {
		_ = a.rename(sid, title)
		a.mu.Lock()
		if ss := a.sessions[sid]; ss != nil {
			ss.nudged = true
		}
		a.mu.Unlock()
	})
	if err != nil {
		fail(err)
		return
	}
	_, _ = h.props.update(p.ID, func(q *reviewProposal) error {
		q.Applier = sid
		for i := range q.Items {
			if q.Items[i].Approved {
				q.Items[i].Outcome = "branch " + p.Branch
			}
		}
		return nil
	})
	h.appendLog(p.Kind, p.Cwd, fmt.Sprintf("%s | %s | applied on %s | %s", day, cmpOr(p.TaskKind, "unknown"), p.Branch, strings.Join(titles, "; ")))
	s.Logf("dun-acp: review %s: applying on %s in session %s", p.ID, p.Branch, sid)
}

// ---- discussing

// discussReview starts (or finds again) the discussion of proposal id: a
// session of the reviewed agent in its folder, told the review and that it
// approves nothing.
func (s *Server) discussReview(ctx context.Context, id string) (planSession, error) {
	h := s.reviews
	p, ok := h.props.get(id)
	if !ok || p.State != propPending {
		return planSession{}, errNoReview
	}
	title := titleOfArg("Discuss: " + strings.ToLower(reviewKindName(p.Kind)) + " of " + p.Title)
	if p.Discuss != "" {
		return planSession{Agent: p.Agent, SessionID: p.Discuss, Name: title, Cwd: p.Cwd}, nil
	}
	a := s.agent(p.Agent)
	if a == nil {
		return planSession{}, fmt.Errorf("no agent %s", p.Agent)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The person wants to talk over a %s of the closed session %q (in %s) before deciding on it. Its items:\n\n", strings.ToLower(reviewKindName(p.Kind)), p.Title, p.Cwd)
	for _, it := range p.Items {
		fmt.Fprintf(&b, "%d. %s\n%s\n\n", it.N, it.Title, it.Body)
	}
	if p.Summary != "" {
		fmt.Fprintf(&b, "The review's summary: %s\n\n", p.Summary)
	}
	if p.Transcript != "" {
		fmt.Fprintf(&b, "The session's transcript: %s\n\n", p.Transcript)
	}
	b.WriteString("Answer the person's questions about it. You do not decide: the person approves items (by number) or rejects the review on its card in Waiting on you, and only that submits anything. Change nothing yourself. Wait for their first question.")
	head := fmt.Sprintf("[A discussion of a session review, from dun-acp: the %s of %q.]", strings.ToLower(reviewKindName(p.Kind)), p.Title)
	ctx, cancel := context.WithTimeout(ctx, initTimeout+10*time.Second)
	defer cancel()
	sid, err := a.startPrompted(ctx, p.Cwd, []json.RawMessage{instrPromptBlock("review", p.Title, "", head, b.String())}, func(sid string) {
		_ = a.rename(sid, title)
		a.mu.Lock()
		if ss := a.sessions[sid]; ss != nil {
			ss.nudged = true
		}
		a.mu.Unlock()
	})
	if err != nil {
		return planSession{}, err
	}
	_, _ = h.props.update(id, func(q *reviewProposal) error { q.Discuss = sid; return nil })
	return planSession{Agent: p.Agent, SessionID: sid, Name: title, Cwd: p.Cwd}, nil
}

// serveReviews serves GET /reviews and POST /reviews/discuss.
func (s *Server) serveReviews(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if strings.HasSuffix(r.URL.Path, "/discuss") {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST", http.StatusMethodNotAllowed)
			return
		}
		var b struct {
			ID string `json:"id"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&b) != nil || b.ID == "" {
			http.Error(w, "{id}", http.StatusBadRequest)
			return
		}
		ps, err := s.discussReview(r.Context(), b.ID)
		if err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, errNoReview) {
				code = http.StatusNotFound
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, http.StatusOK, ps)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": s.reviews.props.all()})
}
