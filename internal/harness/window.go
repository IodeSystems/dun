package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/spendmeter"
	shim "github.com/iodesystems/openai-claude-api-shim"
)

// The context window, when the server will not state it (USER 2026-10-26,
// critical: "dun doesn't learn CTX length, no way to set it"). llama.cpp
// states it at /props; an OpenAI-compatible gateway (OpenRouter, LiteLLM,
// vLLM) does not have /props, so dun ran those sessions with no shaping and
// no generation cap. In order:
//
//	DUN_CONTEXT_TOKENS                     this run
//	the window set for this model          /context config --max N, saved in $DUN_HOME/context.json
//	the server's /props                    llama.cpp, corrallm
//	the model list                         /models (OpenRouter context_length, vLLM max_model_len,
//	                                       Anthropic max_input_tokens),
//	                                       /model/info (LiteLLM max_input_tokens)

// Endpoint is the model in use and where it is: the key the saved window
// is filed under, and what the model list is asked with.
type Endpoint struct {
	URL, Key, Model string
}

func (e Endpoint) windowKey() string {
	return strings.TrimRight(e.URL, "/") + " " + e.Model
}

// ContextConfig is /context config's settings for one model (USER
// 2026-10-26): 0 is "not set", which leaves dun's default or what the server
// states. The environment still wins (DUN_CONTEXT_TOKENS,
// DUN_MAX_OUTPUT_TOKENS).
type ContextConfig struct {
	// Max is the context window, in tokens.
	Max int `json:"max,omitempty"`
	// CompactBuffer is the room kept for the reply, in tokens: the prompt is
	// compacted when it would leave less (default 32,768).
	CompactBuffer int `json:"compact_buffer,omitempty"`
	// ToolLOD is the length, in characters, past which an older tool result
	// is sent as a stub (default 4,000).
	ToolLOD int `json:"tool_lod,omitempty"`
	// RecapNudge is the conversation size, in tokens, at which dun reminds
	// the model it can recap (default 20,000).
	RecapNudge int `json:"recap_nudge,omitempty"`
	// Ceiling is the per-model quality ceiling Q, in tokens: the prompt is
	// shaped to min(window - the response's reserve, Q). 0 = not set, which
	// leaves the shape target at window - reserve. Big-window models
	// otherwise run unshaped, because the bounding rungs only trigger near
	// the window, and a prompt that long is past where the model's quality
	// was tuned.
	Ceiling int `json:"ceiling,omitempty"`
	// CacheTTL is the provider's prompt-cache TTL, in seconds: the cold-cache
	// boundary fold runs before a request whose gap since the last response
	// exceeds it, so the cold read is not paid for an unshrunken prompt.
	// 0 = not set; the cold-cache fold is then disabled.
	CacheTTL int `json:"cache_ttl,omitempty"`
	// Budget is the per-model spend budget: what this model has spent, in
	// the currency the gateway reports, when the run stops and the budget is
	// reported as the reason (the gate is the spend meter's reached state).
	// 0 = not set.
	Budget float64 `json:"budget,omitempty"`
}

func contextFile() string { return filepath.Join(DunHome(), "context.json") }

func loadContexts() map[string]ContextConfig {
	m := map[string]ContextConfig{}
	if b, err := os.ReadFile(contextFile()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// savedContext is e's model's settings.
func savedContext(e Endpoint) ContextConfig {
	if e.Model == "" {
		return ContextConfig{}
	}
	return loadContexts()[e.windowKey()]
}

// saveContext files c for e's model; an all-zero c removes it.
func saveContext(e Endpoint, c ContextConfig) error {
	m := loadContexts()
	if c == (ContextConfig{}) {
		delete(m, e.windowKey())
	} else {
		m[e.windowKey()] = c
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(DunHome(), 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(contextFile(), append(b, '\n'), 0o600)
}

// savedWindow is the window set for e, 0 when none is.
func savedWindow(e Endpoint) int { return savedContext(e).Max }

// The settings in force in this process (one session's harness per engine;
// its children share them), read where each one decides.
var ctxOverride struct {
	compactBuffer, toolLOD, recapNudge, ceiling, cacheTTL atomic.Int64
	budget                                                atomic.Uint64 // math.Float64bits; 0 = not set
}

// applyContextConfig puts c's buffer, stub length, nudge, ceiling and cache
// TTL in force.
func applyContextConfig(c ContextConfig) {
	ctxOverride.compactBuffer.Store(int64(c.CompactBuffer))
	ctxOverride.toolLOD.Store(int64(c.ToolLOD))
	ctxOverride.recapNudge.Store(int64(c.RecapNudge))
	ctxOverride.ceiling.Store(int64(c.Ceiling))
	ctxOverride.cacheTTL.Store(int64(c.CacheTTL))
	ctxOverride.budget.Store(math.Float64bits(c.Budget))
}

// modelBudget is the per-model spend budget in force, 0 = not set.
func modelBudget() float64 { return math.Float64frombits(ctxOverride.budget.Load()) }

// defaultToolLOD is the stub length when none is set.
const defaultToolLOD = 4000

// lodChars is the tool-result stub length in force.
func lodChars() int {
	if n := ctxOverride.toolLOD.Load(); n > 0 {
		return int(n)
	}
	return defaultToolLOD
}

// ceilingTokens is the per-model quality ceiling Q in force, 0 = not set.
func ceilingTokens() int {
	if n := ctxOverride.ceiling.Load(); n > 0 {
		return int(n)
	}
	return 0
}

// cacheTTLSeconds is the provider's prompt-cache TTL in force, 0 = not set
// (the cold-cache boundary fold is disabled).
func cacheTTLSeconds() int {
	if n := ctxOverride.cacheTTL.Load(); n > 0 {
		return int(n)
	}
	return 0
}

var windowHTTP = &http.Client{Timeout: contextWindowTimeout}

// modelsURLs are where e's model list may be, in order: like agentkit's
// chatURL, a base with no /v1 is the host, so /v1/models comes first. Asking
// only base+"/models" of https://llm.iodesystems.com got corrallm's web page,
// and every TB2.1 trial ran with no window known (2026-11-07).
func modelsURLs(url string) []string {
	base := strings.TrimRight(url, "/")
	if strings.HasSuffix(base, "/v1") {
		return []string{base + "/models"}
	}
	return []string{base + "/v1/models", base + "/models"}
}

// getModels reads e's model list into v from the first of modelsURLs that
// answers with one.
func getModels(ctx context.Context, e Endpoint, v any) bool {
	for _, u := range modelsURLs(e.URL) {
		if getListed(ctx, e, u, v) {
			return true
		}
	}
	return false
}

// getListed reads one of e's model-list endpoints into v.
func getListed(ctx context.Context, e Endpoint, u string, v any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}
	// Anthropic's own /models refuses a request that names no version.
	if req.URL.Hostname() == "api.anthropic.com" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	resp, err := windowHTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return err == nil && json.Unmarshal(b, v) == nil
}

// listedWindow is the window e's model list states for its model: the
// OpenAI-style /models (OpenRouter, vLLM), else LiteLLM's /model/info.
func listedWindow(ctx context.Context, e Endpoint) int {
	if e.URL == "" || e.Model == "" {
		return 0
	}
	base := strings.TrimRight(e.URL, "/")
	get := func(u string, v any) bool { return getListed(ctx, e, u, v) }
	var models struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
			MaxModelLen   int    `json:"max_model_len"`
			ContextWindow int    `json:"context_window"`
			MaxInputToks  int    `json:"max_input_tokens"` // Anthropic's own /models
			Line          string `json:"line"`
			CreatedAt     string `json:"created_at"`
			TopProvider   struct {
				ContextLength int `json:"context_length"`
			} `json:"top_provider"`
		} `json:"data"`
	}
	if getModels(ctx, e, &models) {
		want := e.Model
		if shim.IsAlias(want) {
			var list []shim.Model
			for _, m := range models.Data {
				list = append(list, shim.Model{ID: m.ID, Line: m.Line, CreatedAt: m.CreatedAt})
			}
			if id, ok := shim.Latest(list, want); ok {
				want = id
			}
		}
		for _, m := range models.Data {
			if m.ID != want {
				continue
			}
			for _, n := range []int{m.ContextLength, m.TopProvider.ContextLength, m.MaxModelLen, m.ContextWindow, m.MaxInputToks} {
				if n > 0 {
					return n
				}
			}
		}
	}
	var info struct {
		Data []struct {
			ModelName string `json:"model_name"`
			ModelInfo struct {
				MaxInputTokens int `json:"max_input_tokens"`
				MaxTokens      int `json:"max_tokens"`
			} `json:"model_info"`
		} `json:"data"`
	}
	for _, u := range []string{base + "/model/info", strings.TrimSuffix(base, "/v1") + "/model/info"} {
		if !get(u, &info) {
			continue
		}
		for _, m := range info.Data {
			if m.ModelName != e.Model {
				continue
			}
			if m.ModelInfo.MaxInputTokens > 0 {
				return m.ModelInfo.MaxInputTokens
			}
			if m.ModelInfo.MaxTokens > 0 {
				return m.ModelInfo.MaxTokens
			}
		}
	}
	return 0
}

// SetWindow sets this session's context window and files it for the model
// (/context config --max N); 0 forgets the saved one and asks again. It
// arms shaping and the generation cap from the next build.
func (h *Harness) SetWindow(ctx context.Context, n int) (string, error) {
	e := h.cfg.Endpoint
	if n < 0 {
		return "", fmt.Errorf("a window is a number of tokens (131072, 128k) or auto")
	}
	if e.Model != "" {
		c := savedContext(e)
		c.Max = n
		if err := saveContext(e, c); err != nil {
			return "", err
		}
	}
	if n > 0 {
		h.window.Store(int64(n))
		h.windowRunner, h.windowSrc = nil, "the window set for "+e.Model+" (/context config --max)"
		return fmt.Sprintf("context window: %s tokens for %s (saved; compaction and the response cap use it from the next request)", numfmt.Grouped(n), e.Model), nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*contextWindowTimeout)
	defer cancel()
	got, src := h.askWindow(cctx, h.cfg.Client)
	h.window.Store(int64(got))
	h.windowSrc = src
	if got == 0 {
		h.windowRunner, h.windowAsks, h.windowSkip = h.cfg.Client, 0, 0
		return "context window: auto — the server states none; /context config --max <tokens> sets it", nil
	}
	h.windowRunner = nil
	return fmt.Sprintf("context window: auto — %s tokens, from %s", numfmt.Grouped(got), src), nil
}

// WindowStatus is the window in force and where it came from.
func (h *Harness) WindowStatus() (int, string) { return h.windowTokens(), h.windowSrc }

// ParseTokens reads "131072", "128k" or "1m". k and m are thousands and
// millions: a window read a little small compacts a little early, one read
// large (128k as 131,072 for a 128,000 model) overflows.
func ParseTokens(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, ",", "")))
	mult := 1
	switch {
	case strings.HasSuffix(s, "k"):
		mult, s = 1000, strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult, s = 1000*1000, strings.TrimSuffix(s, "m")
	}
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not a number of tokens", s)
	}
	return n * mult, nil
}

// ContextKeys are /context config's settings, as its flags name them.
var ContextKeys = []string{"max", "compact-buffer", "tool-lod", "recap-nudge", "ceiling", "cache-ttl", "budget"}

// ConfigureContext sets some of /context config's settings for this model
// and saves them: changes maps a ContextKeys name to its value, 0 for the
// default (max: ask the server again). They are in force from the next
// request.
func (h *Harness) ConfigureContext(ctx context.Context, changes map[string]float64) (string, error) {
	e := h.cfg.Endpoint
	c := savedContext(e)
	for k, v := range changes {
		if v < 0 {
			return "", fmt.Errorf("--%s: a number, or default", k)
		}
		switch k {
		case "max":
			// SetWindow saves it and resolves the window now.
		case "compact-buffer":
			if v > 0 && v < minOutputTokens {
				return "", fmt.Errorf("--compact-buffer: at least %s tokens (a reply needs room)", numfmt.Grouped(minOutputTokens))
			}
			c.CompactBuffer = int(v)
		case "tool-lod":
			if v > 0 && v < 200 {
				return "", fmt.Errorf("--tool-lod: at least 200 characters")
			}
			c.ToolLOD = int(v)
		case "recap-nudge":
			c.RecapNudge = int(v)
		case "ceiling":
			c.Ceiling = int(v)
		case "cache-ttl":
			c.CacheTTL = int(v)
		case "budget":
			c.Budget = v
		default:
			return "", fmt.Errorf("unknown setting --%s (%s)", k, strings.Join(ContextKeys, ", "))
		}
	}
	if e.Model != "" {
		c.Max = savedWindow(e)
		if err := saveContext(e, c); err != nil {
			return "", err
		}
	}
	applyContextConfig(c)
	h.applyModelBudget() // the meter gates on the budget now in force
	if v, ok := changes["max"]; ok {
		if _, err := h.SetWindow(ctx, int(v)); err != nil {
			return "", err
		}
	}
	h.writeHarnessInfo()
	return h.ContextStatus() + " (saved for " + e.Model + "; from the next request)", nil
}

// ContextStatus is the settings in force, in words.
func (h *Harness) ContextStatus() string {
	n, src := h.WindowStatus()
	max := "unknown (set it: --max)"
	if n > 0 {
		max = numfmt.Grouped(n) + " tokens, from " + src
	}
	ceiling := numfmt.Grouped(ceilingTokens())
	if ceilingTokens() == 0 {
		ceiling = "unset (window minus the response's reserve)"
	}
	ttl := numfmt.Grouped(cacheTTLSeconds()) + "s"
	if cacheTTLSeconds() == 0 {
		ttl = "unset"
	}
	budget := "unset"
	if b := modelBudget(); b > 0 {
		budget = fmt.Sprintf("%g", b)
	}
	return fmt.Sprintf("context: max %s · compact-buffer %s · tool-lod %s chars · recap-nudge %s · ceiling %s · cache-ttl %s · budget %s",
		max, numfmt.Grouped(maxOutputTokens()), numfmt.Grouped(lodChars()), numfmt.Grouped(h.nudgeKnob(nudgeRecapWindow, "tokens")), ceiling, ttl, budget)
}

// ModelBudget is the per-model spend budget in force, 0 = not set.
func (h *Harness) ModelBudget() float64 { return modelBudget() }

// applyModelBudget puts the budget in force on the spend meter, whose
// reached state gates the run (spendmeter/budget.go: cmd/dun reads it to
// stop and report the budget as the reason). The budget counts the model's
// spend in the meter's currency; with no cost reported yet the meter has no
// currency, so the budget stays saved for the next start or change.
func (h *Harness) applyModelBudget() {
	if h.cfg.Spend == nil {
		return
	}
	cur := h.cfg.Spend.Snapshot().Currency
	if cur == "" {
		return
	}
	h.cfg.Spend.SetModelBudget(h.cfg.Endpoint.Model, cur, modelBudget())
}

// ApplyPendingModelBudget puts a budget that is set but not yet on the
// meter onto it, once the meter knows its currency: a budget set before the
// first cost was reported (a fresh home, no ledger) would otherwise not gate
// until the next start or /context config. cmd/dun calls it after each usage
// note, before reading the reached state; with no budget, or one already on
// the meter, it does nothing.
func (h *Harness) ApplyPendingModelBudget() {
	if h.cfg.Spend == nil || modelBudget() <= 0 {
		return
	}
	for _, st := range h.cfg.Spend.ModelBudgets() {
		if st.Model == h.cfg.Endpoint.Model {
			return
		}
	}
	h.applyModelBudget()
}

// ErrBudgetReached refuses a turn: the model's spend budget (/context
// config --budget) is reached. The error's text names the model and the
// budget; raising or clearing the budget lets the next turn run.
var ErrBudgetReached = errors.New("spend budget reached")

// budgetRefusal is the turn's refusal while the model it would call is at
// or over its spend budget, nil otherwise. The usage gate (cmd/dun
// spend.go) stops a turn when a cost crosses the budget, but that stop can
// miss — no turn running, or the crossing round was the turn's last — so
// every turn checks before its first request, and none runs past the
// budget.
func (h *Harness) budgetRefusal() error {
	if h.cfg.Spend == nil {
		return nil
	}
	for _, st := range h.cfg.Spend.ModelBudgets() {
		if st.Model == h.cfg.Endpoint.Model && st.Reached {
			return fmt.Errorf("%w: %s", ErrBudgetReached, spendmeter.BudgetReason(st))
		}
	}
	return nil
}

// ContextSettings is the settings in force, for a client.
func (h *Harness) ContextSettings() (max int, maxFrom string, compactBuffer, toolLOD, recapNudge, ceiling, cacheTTL int, budget float64) {
	n, src := h.WindowStatus()
	return n, src, maxOutputTokens(), lodChars(), h.nudgeKnob(nudgeRecapWindow, "tokens"), ceilingTokens(), cacheTTLSeconds(), modelBudget()
}

// NewTestHarness is a harness with only an endpoint, for a client's tests of
// /context config.
func NewTestHarness(e Endpoint) *Harness { return &Harness{cfg: Config{Endpoint: e}} }
