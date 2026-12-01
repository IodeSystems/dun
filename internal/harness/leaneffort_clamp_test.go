package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// templateRefusal is corrallm's 400 for a level a llama.cpp chat template
// does not take, verbatim but the level (qab-L2, 2026-11-28).
func templateRefusal(level string, takes []string) string {
	return `{"error":{"code":400,"message":"reasoning_effort \"` + level + `\" is not supported by the chat template, supported levels: ` +
		strings.Join(takes, ", ") + `","type":"invalid_request_error"}}`
}

// levelsClient is a client whose record refuses every ladder level but takes.
func levelsClient(takes []string) *llm.Client {
	c := llm.NewClient("http://levels.test/v1", "", "m")
	c.SetReasoningDialect(llm.DialectOpenAI)
	if takes == nil {
		return c
	}
	var no []string
	for _, l := range leanEffortLadder {
		if !slices.Contains(takes, l) {
			no = append(no, l)
		}
	}
	c.SetCapabilities(llm.Capabilities{Facts: map[string]llm.Fact{
		llm.CapReasoningEffortsRefused: {Value: strings.Join(no, ","), Source: llm.SourceRefused},
	}})
	return c
}

// The clamp per supported set (agentkit's EffortFor, through the session's
// client): a refused level goes to the nearest lower level taken, else the
// nearest higher; a step-up stops at the highest taken.
func TestEffortMap_PerSupportedSet(t *testing.T) {
	cases := []struct {
		name  string
		takes []string
		want  map[string]string // asked → sent
		top   string
	}{
		{"low,medium,xhigh", []string{"low", "medium", "xhigh"},
			map[string]string{"minimal": "low", "low": "low", "medium": "medium", "high": "medium", "xhigh": "xhigh", "max": "xhigh"}, "xhigh"},
		{"low,medium,high", []string{"low", "medium", "high"},
			map[string]string{"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "high", "max": "high"}, "high"},
		{"none known", nil,
			map[string]string{"minimal": "minimal", "low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "max"}, "max"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := ProfileOf("", "m", levelsClient(tc.takes), 0)
			for asked, want := range tc.want {
				if got := efforts.Clamp(p, asked).Effective; got != want {
					t.Errorf("%s: sent %s, want %s", asked, got, want)
				}
			}
			// Step-up: never past the highest taken, never a level refused.
			for _, from := range []string{"low", "medium", "high", "xhigh"} {
				for n := 1; n <= 6; n++ {
					got := leanStepUp(p, from, n)
					if eff, _ := clampEffort(p, got); eff != got {
						t.Errorf("step-up %s+%d = %s, a level the model does not take", from, n, got)
					}
				}
				if got := leanStepUp(p, from, 6); got != tc.top && tc.top != "" {
					t.Errorf("step-up %s+6 = %s, want %s", from, got, tc.top)
				}
			}
		})
	}
	if got := leanStepUp(ProfileOf("", "m", levelsClient([]string{"low", "medium", "xhigh"}), 0), "medium", 1); got != "xhigh" {
		t.Errorf("medium+1 on low,medium,xhigh = %s, want xhigh", got)
	}
}

// levelServer takes the levels in takes; any other reasoning_effort gets
// refuse(level) as a 400. bodies keeps every request.
type levelServer struct {
	*httptest.Server
	takes  []string
	refuse func(level string) string
	mu     sync.Mutex
	bodies []map[string]any
}

func newLevelServer(t *testing.T, takes []string) *levelServer {
	s := &levelServer{takes: takes}
	s.refuse = func(l string) string { return templateRefusal(l, takes) }
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(b, &body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		if e, ok := body["reasoning_effort"].(string); ok && !slices.Contains(s.takes, e) {
			w.WriteHeader(400)
			io.WriteString(w, s.refuse(e))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *levelServer) sentEfforts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, b := range s.bodies {
		e, _ := b["reasoning_effort"].(string)
		out = append(out, orStr(e, "-"))
	}
	return out
}

func (s *levelServer) client() *llm.Client {
	c := llm.NewClient(s.URL+"/v1", "", "local-27B")
	c.SetReasoningDialect(llm.DialectOpenAI)
	c.RetryBudget = time.Millisecond
	TrackCaps(c, "")
	return c
}

// round runs one main-role round of h through r at h's effort.
func round(t *testing.T, h *Harness) {
	t.Helper()
	opts := &llm.ChatOpts{}
	h.sessionOpts(opts, RoleMain)
	text, errMsg, _, err := collectText(context.Background(), h.teeTurn(h.client, nil), []llm.Message{{Role: "user", Content: "hi"}}, nil, opts)
	if err != nil || errMsg != "" || text != "hi" {
		t.Fatalf("round: %q %q %v", text, errMsg, err)
	}
}

// A refusal agentkit knows (OpenAI's wording) is learned and the round is
// sent once more, clamped: the round does not fail, and the next round sends
// the clamped level at once. (llama.cpp's template wording, qab-L2, is not
// one agentkit v0.44.2 knows: that round fails.)
func TestEffortMap_KnownRefusalResent(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	srv.refuse = func(l string) string {
		return `{"error":{"message":"Invalid value: '` + l + `'. Supported values are: 'low', 'medium', and 'xhigh'.","type":"invalid_request_error","param":"reasoning_effort","code":"unsupported_value"}}`
	}
	h := newNoteHarness(t)
	h.client = srv.client()
	h.effort.Store(EffortHigh)
	round(t, h)
	round(t, h)
	if got := strings.Join(srv.sentEfforts(), " "); got != "high medium medium" {
		t.Errorf("sent %s, want high medium medium", got)
	}
}

// A step's point on the model's own ladder, the parent's as a child's
// (USER 2026-12-01): its decimal, spread over the levels the model takes;
// the tier words no longer keep the 2026-11-28 rule (lowest, middle,
// highest).
func TestStepLevel_PerLadder(t *testing.T) {
	for _, tc := range []struct {
		takes []string
		want  string // low-low medium high-high
	}{
		{[]string{"low", "medium", "xhigh"}, "low medium xhigh"},
		{[]string{"low", "medium", "high"}, "low medium high"},
		{nil, "low high xhigh"},
	} {
		p := ProfileOf("", "m", levelsClient(tc.takes), 0)
		var got []string
		for _, w := range []string{"low-low", "medium", "high-high"} {
			got = append(got, (&Harness{}).stepLevel(p, w))
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%v: %s, want %s", tc.takes, g, tc.want)
		}
	}
}

// Lean: a step's high on a model that takes low, medium, xhigh is xhigh,
// and the effort event says both; a step-up at the model's highest does not
// fire.
func TestEffortMap_LeanStepAndStepUpCeiling(t *testing.T) {
	rec := &advanceRec{}
	c := levelsClient([]string{"low", "medium", "xhigh"})
	h, _ := leanHarness(t, rec.opt, func(cfg *Config) { cfg.Client = capsRunner{scriptRunner: &scriptRunner{}, client: c} })
	if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "hard", "effort": "high-high", "done_when": "it works"}); msg != "" {
		t.Fatal(msg)
	}
	notes := rec.notes()
	if len(notes) != 1 || notes[0].Level != "xhigh" || notes[0].Asked != "high-high" || notes[0].Source != effortFromStep {
		t.Fatalf("effort events %+v, want one {xhigh, asked high-high, step}", notes)
	}
	opts := &llm.ChatOpts{}
	if ch := h.sessionOpts(opts, RoleMain); ch.Effective != "xhigh" || opts.Effort != llm.EffortXHigh {
		t.Errorf("step's request: %+v %q", ch, opts.Effort)
	}
	for range 6 {
		h.leanNoteResult(true)
	}
	if eff, _ := rec.take(); len(eff) != 0 {
		t.Errorf("step-up at the model's highest: events %v", eff)
	}
	if w := h.leanEffort(h.leanBase()); w != "xhigh" {
		t.Errorf("after the failed results: %q, want xhigh", w)
	}
}

// notes is the effort events since the last take, taken.
func (a *advanceRec) notes() []EffortNote {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.efforts
	a.efforts, a.adv = nil, nil
	return out
}

// qab-L2's endpoint, its exact 400 (llama.cpp chat template behind
// corrallm, takes low, medium, xhigh): a step's 3.6 is high on the guessed
// ladder (low, medium, high, xhigh) and gets one 400, agentkit learns the
// set and resends (its clamp: medium), and the step's next request is .6
// on the learned ladder, xhigh; the run goes on, and the effort event says
// the new level.
func TestLean_TemplateRefusalLearnedThenStepHighIsXHigh(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	rec := &advanceRec{}
	h, _ := leanHarness(t, rec.opt, func(cfg *Config) { cfg.Client = srv.client() })
	if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "hard", "effort": "3.6", "done_when": "it works"}); msg != "" {
		t.Fatal(msg)
	}
	if n := rec.notes(); len(n) != 1 || n[0].Level != "high" || n[0].Asked != "3.6" {
		t.Fatalf("before the record knows: %+v", n)
	}
	before := len(srv.sentEfforts()) // the session's own side calls, no effort
	round(t, h)
	round(t, h)
	if got := strings.Join(srv.sentEfforts()[before:], " "); got != "high medium xhigh" {
		t.Errorf("sent %s, want high medium xhigh (one 400, agentkit's resend, then the mapped level)", got)
	}
	if n := rec.notes(); len(n) != 1 || n[0].Level != "xhigh" || n[0].Asked != "3.6" || n[0].Source != effortFromStep {
		t.Errorf("effort event after the learn: %+v, want {xhigh, asked 3.6, step}", n)
	}
}
