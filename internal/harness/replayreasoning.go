package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// replayreasoning.go: whether the turn's earlier reasoning goes back to the
// model within one turn's tool loop (Carl 2026-12-07). A capability of the
// endpoint+model, decided like the others, not a blanket switch.
//
// Across user turns dun never sends reasoning back: thinking is scratch, and
// conclusions go in the messages (USER 2026-12-06). That stays: the mode is
// agent.ReplayTurn or agent.ReplayNone, with one exception: a provider whose
// API refuses a tool request that lacks earlier turns' reasoning (DeepSeek
// V3.2+ in thinking mode, 400 "Missing `reasoning_content`") gets ReplayAll
// from the family table, since the alternative is no tool loop at all.
//
// Within a turn, interleaved-thinking models expect it. Qwen3's chat template
// renders reasoning_content for the assistant messages after the last user
// query, and an empty <think></think> when none is sent; Anthropic requires
// the thinking blocks with tool use; Kimi K2 Thinking and MiniMax M2 say keep
// it. Measured 2026-12-07: Qwen4-35B-A3B on basalt thought in 13% of dun's
// rounds and 74% of pi's on the same tasks; pi sends each thinking block back
// in the field it came in (pi-ai openai-completions.js). DeepSeek R1's API
// rejects reasoning_content in input.
//
// The decision, first that answers:
//
//	learned    a 4xx named the replayed field: agentkit records
//	           reasoning.replay=refused (source refused), resends without it
//	           and skips it after (llm/replay.go); TrackCaps stores it. It also
//	           beats the override: the field could not be sent anyway.
//	override   DUN_REPLAY_REASONING=turn|none, for A/B runs
//	template   the server's chat template (GET /props) reads reasoning_content
//	           on its messages: recorded reasoning.replay=wanted, source
//	           declared (the endpoint's own claim), so evidence replaces it
//	declared   replayFamilies below, by model id
//	unknown    none: requests stay byte-identical to before
//
// The family answer is not put in the record: it is dun's table, recomputed
// each start, and a stored copy would outlive a fix to the table (as host
// facts are not stored, capstore.go).

// replayEnv is the A/B override.
const replayEnv = "DUN_REPLAY_REASONING"

// Values of llm.CapReasoningReplay. agentkit reads only "refused"; dun adds
// "wanted", from the template.
const (
	replayWanted  = "wanted"
	replayRefused = "refused"
)

// replayChoice is the decision and where it came from.
type replayChoice struct {
	mode   agent.ReasoningReplay
	source string // learned, override, template, declared, unknown
	why    string
}

func (c replayChoice) String() string {
	mode := string(c.mode)
	if c.mode == agent.ReplayNone {
		mode = "none"
	}
	return mode + " (" + c.source + ": " + c.why + ")"
}

// replayFamilies is what dun knows of model families whose servers expose no
// template, matched in order on the model id lowercased with -, _, . and
// spaces removed. Small on purpose: each row cites its evidence; a model not
// here is unknown until its template or a refusal says.
var replayFamilies = []struct {
	has   []string // every one must be in the id
	wants bool
	all   bool // every turn's reasoning, not only this turn's (the API demands it)
	why   string
}{
	// First: an R1 distill is named for its base (Qwen, Llama) too.
	{[]string{"deepseekr1"}, false, false, "DeepSeek R1's API rejects reasoning_content in input"},
	// V3.2 and later (deepseek-chat, deepseek-reasoner, deepseek-v4-*): with
	// tools in thinking mode "the reasoning_content must be fully passed back
	// to the API in all subsequent requests", previous user turns included,
	// else a 400 (api-docs.deepseek.com/guides/thinking_mode, read 2026-12-08).
	{[]string{"deepseek"}, true, true, "DeepSeek thinking mode with tools requires every turn's reasoning_content back"},
	{[]string{"claude"}, true, false, "Anthropic requires the signed thinking blocks with tool use"},
	// Qwen3 and later: the template renders reasoning_content after the last
	// user query (ns.last_query_index), an empty think block when none is sent.
	{[]string{"qwen3"}, true, false, "Qwen3+ chat template renders reasoning after the last user query"},
	{[]string{"qwen4"}, true, false, "Qwen3+ chat template renders reasoning after the last user query"},
	{[]string{"kimik2", "thinking"}, true, false, "Kimi K2 Thinking: keep reasoning_content within a tool loop"},
	{[]string{"minimaxm2"}, true, false, "MiniMax M2: keep the think content in history"},
	// GLM 4.5+: the template renders reasoning_content for assistant messages
	// after the last user message (ns.last_user_index).
	{[]string{"glm45"}, true, false, "GLM 4.5+ chat template renders reasoning after the last user message"},
	{[]string{"glm46"}, true, false, "GLM 4.5+ chat template renders reasoning after the last user message"},
	{[]string{"glm47"}, true, false, "GLM 4.5+ chat template renders reasoning after the last user message"},
	{[]string{"glm5"}, true, false, "GLM 4.5+ chat template renders reasoning after the last user message"},
}

var replayIDStrip = strings.NewReplacer("-", "", "_", "", ".", "", " ", "")

// declaredReplay is the family table's answer for model; known false when no
// row matches.
func declaredReplay(model string) (mode agent.ReasoningReplay, known bool, why string) {
	id := replayIDStrip.Replace(strings.ToLower(model))
	for _, f := range replayFamilies {
		all := true
		for _, s := range f.has {
			if !strings.Contains(id, s) {
				all = false
				break
			}
		}
		if all {
			switch {
			case f.wants && f.all:
				return agent.ReplayAll, true, f.why
			case f.wants:
				return agent.ReplayTurn, true, f.why
			}
			return agent.ReplayNone, true, f.why
		}
	}
	return agent.ReplayNone, false, ""
}

// reTemplateReasoning finds a template that reads reasoning_content off a
// message: Qwen's message.reasoning_content, GLM's m.reasoning_content, a
// message['reasoning_content'] form. A chat template only reads the input
// messages, so reading the field is rendering it for some assistant turn.
var reTemplateReasoning = regexp.MustCompile(`\.\s*reasoning_content\b|\[\s*['"]reasoning_content['"]\s*\]`)

// templateRendersReasoning reports whether a Jinja chat template renders an
// assistant message's reasoning_content.
func templateRendersReasoning(tmpl string) bool { return reTemplateReasoning.MatchString(tmpl) }

// propsTimeout bounds each /props read: it runs at startup, and a server that
// does not answer costs the template answer, not the start.
const propsTimeout = 5 * time.Second

// propsURLs are where e's model's llama-server /props may be: corrallm's
// passthrough (GET /props?model=<id>, which a plain llama-server ignores the
// query of), corrallm's /upstream form (as agentkit's ContextWindow asks),
// then the bare /props of a direct llama-server.
func propsURLs(e Endpoint) []string {
	root := strings.TrimSuffix(strings.TrimRight(e.URL, "/"), "/v1")
	return []string{
		root + "/props?model=" + url.QueryEscape(e.Model),
		root + "/upstream/" + e.Model + "/props",
		root + "/props",
	}
}

// propsTemplate reads the chat template of e's model from the first of
// propsURLs that answers with a props object. found false: none did (404,
// HTML, no server). A props object with no template is found with tmpl "".
// preserve is the server's own chat_template_caps.supports_preserve_reasoning
// when it says one, nil otherwise.
func propsTemplate(ctx context.Context, e Endpoint) (tmpl, from string, preserve *bool, found bool) {
	if e.URL == "" || e.Model == "" {
		return "", "", nil, false
	}
	for _, u := range propsURLs(e) {
		if t, pr, ok := readProps(ctx, e, u); ok {
			return t, u, pr, true
		}
	}
	return "", "", nil, false
}

// readProps reads one /props. Not ok for anything but a JSON object holding
// chat_template: corrallm answers an unknown path with its index.html.
func readProps(ctx context.Context, e Endpoint, u string) (string, *bool, bool) {
	cctx, cancel := context.WithTimeout(ctx, propsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return "", nil, false
	}
	if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}
	resp, err := windowHTTP.Do(req)
	if err != nil {
		return "", nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", nil, false
	}
	var p struct {
		Template        *string `json:"chat_template"`
		TemplateToolUse string  `json:"chat_template_tool_use"`
		// The server's own word, where it renders prompts without a Jinja
		// template: basalt's chat_template is "qwen4 encoder (…py)", and it
		// says supports_preserve_reasoning instead (corrallm, 2026-12-07).
		// llama.cpp's caps carry the same flag.
		Caps struct {
			Preserve *bool `json:"supports_preserve_reasoning"`
		} `json:"chat_template_caps"`
	}
	if json.Unmarshal(b, &p) != nil || p.Template == nil {
		return "", nil, false
	}
	// A tool loop renders with the tool-use template when the server has one.
	return strings.TrimSpace(*p.Template + "\n" + p.TemplateToolUse), p.Caps.Preserve, true
}

// capsRecorder is the part of *llm.Client the template answer is recorded
// through; a fake runner has none, and the answer is then used unrecorded.
type capsRecorder interface {
	ProviderCapabilities() []llm.Capabilities
	SetCapabilities(llm.Capabilities)
}

// recordTemplateReplay puts the template's answer in the endpoint's record
// ("" provider): wanted when it renders reasoning, removed when a template was
// read that does not (it replaced the one that did). Only a declared fact is
// ever written or removed: a refusal or a host pin is left alone, here and on
// any route, so a fresh claim cannot shadow evidence in agentkit's merge
// (mergeKey takes the newest for this key). Reports whether it changed.
func recordTemplateReplay(c capsRecorder, renders bool, evidence string) bool {
	recs := c.ProviderCapabilities()
	root := llm.Capabilities{Facts: map[string]llm.Fact{}}
	for _, r := range recs {
		if f, ok := r.Facts[llm.CapReasoningReplay]; ok && f.Source != llm.SourceDeclared {
			return false
		}
		if r.Provider == "" {
			root = r
		}
	}
	old, had := root.Facts[llm.CapReasoningReplay]
	switch {
	case renders && (!had || old.Value != replayWanted):
		root.Facts[llm.CapReasoningReplay] = llm.Fact{Value: replayWanted, Source: llm.SourceDeclared,
			Evidence: evidence, At: time.Now()}
	case !renders && had:
		delete(root.Facts, llm.CapReasoningReplay)
	default:
		return false
	}
	c.SetCapabilities(root)
	if lc, ok := c.(*llm.Client); ok {
		if err := storeSnapshot(lc); err != nil {
			log.Printf("dun: capabilities: not stored: %v", err)
		}
	}
	return true
}

// replayFact is the record's reasoning.replay over every route: refused when
// any route refused it (one refusal means the field can fail), else the "" or
// any route's other fact.
func replayFact(runner any) (llm.Fact, bool) {
	var recs []llm.Capabilities
	switch c := runner.(type) {
	case interface{ ProviderCapabilities() []llm.Capabilities }:
		recs = c.ProviderCapabilities()
	case interface{ Capabilities() llm.Capabilities }:
		recs = []llm.Capabilities{c.Capabilities()}
	default:
		return llm.Fact{}, false
	}
	var found llm.Fact
	var ok bool
	for _, r := range recs {
		f, has := r.Facts[llm.CapReasoningReplay]
		if !has {
			continue
		}
		if strings.TrimSpace(f.Value) == replayRefused {
			return f, true
		}
		found, ok = f, true
	}
	return found, ok
}

// decideReplay is the decision from what is known: the record's fact, the
// override's value, and the model id. Pure.
func decideReplay(fact llm.Fact, hasFact bool, override, model string) replayChoice {
	refused := hasFact && strings.TrimSpace(fact.Value) == replayRefused
	if refused {
		why := "the endpoint refused the field: " + fact.Evidence
		if override != "" {
			why += "; " + replayEnv + "=" + override + " not applied"
		}
		return replayChoice{agent.ReplayNone, "learned", why}
	}
	switch strings.ToLower(strings.TrimSpace(override)) {
	case "":
	case "turn":
		return replayChoice{agent.ReplayTurn, "override", replayEnv + "=turn"}
	case "none", "off":
		return replayChoice{agent.ReplayNone, "override", replayEnv + "=" + override}
	default:
		log.Printf("dun: ignoring invalid %s=%q (turn or none)", replayEnv, override)
	}
	if hasFact && strings.TrimSpace(fact.Value) == replayWanted {
		return replayChoice{agent.ReplayTurn, "template", fact.Evidence}
	}
	if mode, known, why := declaredReplay(model); known {
		return replayChoice{mode, "declared", why}
	}
	return replayChoice{agent.ReplayNone, "unknown", "no template that reads reasoning_content, no refusal, model not in the family table"}
}

// replayResolved caches the decision per endpoint+model for the process: a
// child on its parent's model asks /props once, and the line is said once.
var replayResolved sync.Map // windowKey → replayChoice

// resolveReplay reads the template (once per endpoint+model per process),
// records it, decides, and says the decision on stderr once: a benchmark's
// PROVENANCE keeps the line, so an A/B run shows which arm it was.
func resolveReplay(ctx context.Context, e Endpoint, runner any) replayChoice {
	key := e.windowKey()
	if v, ok := replayResolved.Load(key); ok && e.Model != "" {
		return v.(replayChoice)
	}
	fact, has := replayFact(runner)
	if tmpl, from, preserve, found := propsTemplate(ctx, e); found && (tmpl != "" || preserve != nil) {
		// The server's caps flag outranks reading its template: it is the
		// server saying what it does with the field, and a server that renders
		// in code has no template to read (basalt).
		renders := templateRendersReasoning(tmpl)
		ev := "GET " + from + ": chat_template renders reasoning_content"
		if preserve != nil {
			renders = *preserve
			ev = fmt.Sprintf("GET %s: chat_template_caps.supports_preserve_reasoning=%v", from, *preserve)
		}
		if rec, ok := runner.(capsRecorder); ok {
			if recordTemplateReplay(rec, renders, ev) {
				fact, has = replayFact(runner)
			}
		} else if renders && !(has && strings.TrimSpace(fact.Value) == replayRefused) {
			// A runner with no record (a fake): the template still decides.
			fact, has = llm.Fact{Value: replayWanted, Source: llm.SourceDeclared, Evidence: ev}, true
		}
	}
	c := decideReplay(fact, has, os.Getenv(replayEnv), e.Model)
	if e.Model == "" { // a test's harness: nothing to key the once on
		return c
	}
	if _, loaded := replayResolved.LoadOrStore(key, c); !loaded {
		log.Printf("dun: reasoning replay within the turn: %s", c)
	}
	return c
}

// replayLearnedOff turns replay off on a session whose endpoint has refused
// it since the decision: agentkit already drops the field from then on, and
// the policy follows so each request does not report a skip. Called before
// every build (measuredBuild).
func replayLearnedOff(p *agent.ShaperPolicy, runner any) {
	if p.ReplayReasoning == agent.ReplayNone {
		return
	}
	if f, ok := replayFact(runner); ok && strings.TrimSpace(f.Value) == replayRefused {
		p.ReplayReasoning = agent.ReplayNone
		log.Printf("dun: reasoning replay within the turn: none from now on (learned: %s)", f.Evidence)
	}
}
