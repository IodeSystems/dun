package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
)

// reasoningDialects are the values a provider's "reasoning" takes.
var reasoningDialects = []string{llm.DialectOpenAI, llm.DialectOpenRouter, llm.DialectLlamaCpp, llm.DialectAnthropic}

// reasoningDialect is how the endpoint at url is asked to think:
// DUN_REASONING, else the active provider's "reasoning" when it is that
// endpoint, else the saved provider's at url, else the config's; "" detects
// it.
func reasoningDialect(fc dunconfig.DunConfig, url string) (string, error) {
	d := os.Getenv("DUN_REASONING")
	if d == "" {
		if p, ok := fc.Active(); ok && strings.TrimRight(p.URL, "/") == strings.TrimRight(url, "/") {
			d = p.Reasoning
		} else if p, ok := fc.ProviderAt(url); ok {
			d = p.Reasoning
		}
	}
	if d == "" {
		d = fc.Reasoning
	}
	if d != "" && !slices.Contains(reasoningDialects, d) {
		return "", fmt.Errorf("reasoning %q: want %s (or leave it unset to detect)", d, strings.Join(reasoningDialects, ", "))
	}
	return d, nil
}

// effortOff is what off sends to the endpoint at url (ProviderConfig.EffortOff):
// DUN_EFFORT_OFF, else the active provider's when it is that endpoint, else
// the saved provider's at url; "" sends off as off.
func effortOff(fc dunconfig.DunConfig, url string) string {
	if e := os.Getenv("DUN_EFFORT_OFF"); e != "" {
		return e
	}
	if p, ok := fc.Active(); ok && strings.TrimRight(p.URL, "/") == strings.TrimRight(url, "/") {
		return p.EffortOff
	}
	if p, ok := fc.ProviderAt(url); ok {
		return p.EffortOff
	}
	return ""
}

// foldUserIntoToolResult is the provider's fold_user_into_tool_result for
// the endpoint at url: the active provider's when it is that endpoint, else
// the saved provider's at url; false otherwise.
func foldUserIntoToolResult(fc dunconfig.DunConfig, url string) bool {
	if p, ok := fc.Active(); ok && strings.TrimRight(p.URL, "/") == strings.TrimRight(url, "/") {
		return p.FoldUserIntoToolResult
	}
	if p, ok := fc.ProviderAt(url); ok {
		return p.FoldUserIntoToolResult
	}
	return false
}

// noTitleForUser says the session leaves title_for_user out of the tools'
// schemas (harness/titleforuser.go): DUN_TITLE_FOR_USER=0 (1: on, over the
// config), else the endpoint's provider's title_for_user, else the config's;
// on when nothing says.
func noTitleForUser(fc dunconfig.DunConfig, url, env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "0", "false", "off", "no":
		return true
	case "1", "true", "on", "yes":
		return false
	}
	p, ok := fc.Active()
	if !ok || strings.TrimRight(p.URL, "/") != strings.TrimRight(url, "/") {
		p, ok = fc.ProviderAt(url)
	}
	if ok && p.TitleForUser != nil {
		return !*p.TitleForUser
	}
	return fc.TitleForUser != nil && !*fc.TitleForUser
}

// noProvider stands in for the LLM when providerMissing says why: every call
// fails with that, and nothing is contacted.
type noProvider struct{ why error }

func (n noProvider) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	return nil, n.why
}

// Providerless tells the engine there is no provider to pick models from
// (dun.hasProvider): raglit's setup line stays quiet.
func (noProvider) Providerless() bool { return true }

// providerLabel is what the ledger calls the provider at u: its saved name,
// else its host.
func providerLabel(fc dunconfig.DunConfig, u string) string {
	if p, ok := fc.ProviderAt(u); ok && p.Name != "" {
		return p.Name
	}
	return dunconfig.HostName(u)
}

// The wizard itself is a Bubble Tea program — see setup.go (runSetupTUI).

// clientCache builds LLM runners by provider and model name, one per model on
// each endpoint, for the lifetime of the process. Provider "" is the session's
// own (url, key); another is a logged-in provider by name, so a session on the
// Claude API can run its children on a smaller model elsewhere (USER
// 2026-10-30).
//
// Cached rather than constructed per call because a client owns a retry policy
// and its backpressure state: two clients on the same model would each think
// they had the endpoint to themselves and would back off independently against
// one shared rate limit. Children on the same model must contend through ONE
// client, which is also why there is no concurrency cap on sub-agents — the
// client is where the queueing actually happens.
//
// tune and usageFor are applied to each client as it is built, before anyone
// can use it — so a child is asked to think in its endpoint's dialect, with the
// configured retries, and its spend reaches the same meter as the parent's, the
// ledger line naming the provider and model it ran on (dun/spend.go,
// dun/ledger.go).
func clientCache(fc dunconfig.DunConfig, url, key string, tune func(c *llm.Client, url string), usageFor func(url, key, model string) func(llm.Usage)) func(provider, model string) (harness.ChildClient, error) {
	get := clientCachePolicy(fc, url, key, tune, usageFor)
	return func(provider, model string) (harness.ChildClient, error) {
		return get(provider, model, llm.DataPolicyUnset)
	}
}

// clientCachePolicy is clientCache under a data policy (internal/datapolicy):
// each client carries the policy it is built with on every request, and
// AccountZDR when its provider's account has it (or the provider is
// shared: its owner decides); a shared provider's calls under a policy go
// on its /p-zdr/ route. Cached per address, model and policy.
func clientCachePolicy(fc dunconfig.DunConfig, url, key string, tune func(c *llm.Client, url string), usageFor func(url, key, model string) func(llm.Usage)) func(provider, model string, policy llm.DataPolicy) (harness.ChildClient, error) {
	var mu sync.Mutex
	cache := map[string]harness.ChildClient{}
	return func(provider, model string, policy llm.DataPolicy) (harness.ChildClient, error) {
		if strings.TrimSpace(model) == "" {
			return harness.ChildClient{}, fmt.Errorf("no model named")
		}
		u, k := url, key
		pc, _ := fc.ProviderAt(url)
		if provider != "" {
			p, ok := fc.Named(provider)
			if !ok {
				var names []string
				for _, p := range fc.ProviderList() {
					names = append(names, p.Name)
				}
				return harness.ChildClient{}, fmt.Errorf("provider %q is not logged in (logged in: %s)", provider, strings.Join(names, ", "))
			}
			u, k, pc = p.URL, p.Key, p
		}
		if pc.URL == "" {
			pc.URL = u // a flag's address, not saved: still known local or not
		}
		// A blessed model that cannot honour the policy is built without
		// it (no field to a gateway, the owner's /p/ route): the person's
		// blessing, as a confirmed pick is.
		policy = datapolicy.Under(pc, model, policy)
		id := strings.TrimRight(u, "/") + "\x00" + model + "\x00" + string(policy)
		mu.Lock()
		defer mu.Unlock()
		if c, ok := cache[id]; ok {
			return c, nil
		}
		c := llm.NewClient(datapolicy.RouteURL(pc, u, policy), k, model)
		if tune != nil {
			tune(c, u)
		}
		datapolicy.Client(c, pc, policy)
		c.OnUsage = usageFor(u, k, model)
		cc := harness.ChildClient{Runner: c, Endpoint: harness.Endpoint{URL: u, Key: k, Model: model}}
		cache[id] = cc
		return cc, nil
	}
}

// tuneClient sets what the config says about a client on url: how it is asked
// to think (/effort) and its retries.
func tuneClient(fc dunconfig.DunConfig, c *llm.Client, url string) {
	// What this (endpoint, model) is known to do, from DUN_HOME, and what it
	// learns from here (capstore.go). effort_off is pinned there.
	harness.TrackCaps(c, effortOff(fc, url))
	// How /effort's level reaches the model (agentkit's reasoning dialects):
	// a LiteLLM proxy in front of OpenRouter names neither in its address.
	if d, err := reasoningDialect(fc, url); err != nil {
		log.Printf("dun: %v; detecting it", err)
	} else {
		harness.SetReasoningDialect(c, d)
	}
	if fc.Retry5xxAttempts > 0 {
		c.Retry5xxAttempts = fc.Retry5xxAttempts // /retry attempts; the env wins, in harness.Start (retry.go)
	}
	if rb, tb, reqSet, turnSet := parseRetryBudgets(fc); reqSet || turnSet {
		if reqSet {
			c.RetryBudget = rb
		}
		if turnSet {
			if tb == 0 {
				c.DisableTurnRetry = true
			} else {
				c.TurnRetryBudget = tb
			}
		}
	}
	loopWatch.install(c, fc.Loops)
	c.ClaudePrices = dunconfig.LoadPrices()
}

// tagSession names session on every request c sends to url
// (harness.SessionTag); the "user" field only where url's host or its
// configured dialect is known to take it.
func tagSession(fc dunconfig.DunConfig, c *llm.Client, url, session string) {
	d, _ := reasoningDialect(fc, url)
	harness.SessionTag(c, session, url, d)
}

// dropKeyEnv takes dun's LLM keys out of this process's environment, so that
// nothing it starts inherits them: exec, MCP servers, anything the model can make
// print `env`. Run in the engine once its clients hold the keys. A variable whose
// value is one of them goes too, whatever its name (ANTHROPIC_API_KEY); every
// other variable stays, because a project's own tools need theirs.
//
// This stops a key leaking by accident. It is no boundary: exec runs as the user
// and can read config.json. Isolation is --docker.
func dropKeyEnv(fc dunconfig.DunConfig, key string) {
	keys := map[string]bool{}
	for _, k := range append([]string{key, fc.Key}, providerKeys(fc)...) {
		if k != "" {
			keys[k] = true
		}
	}
	for _, kv := range os.Environ() {
		if name, value, ok := strings.Cut(kv, "="); ok && (name == "DUN_LLM_KEY" || keys[value]) {
			os.Unsetenv(name)
		}
	}
}

func providerKeys(fc dunconfig.DunConfig) []string {
	var out []string
	for _, p := range fc.Providers {
		out = append(out, p.Key)
	}
	return out
}

// parseRetryBudgets interprets the persisted retry budgets: request scope (a
// negative value means unbounded) and turn scope ("0" disables the turn-scope
// retry, same as DUN_TURN_RETRY_BUDGET). Empty = unset. Junk is ignored with a
// warning; an env var still wins over both, because applyRetryPolicy and
// turnRetryPolicy only override when set.
func parseRetryBudgets(fc dunconfig.DunConfig) (request, turn time.Duration, requestSet, turnSet bool) {
	if v := fc.RetryBudget; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dun: ignoring invalid retry_budget %q in config\n", v)
		} else {
			request, requestSet = d, true
		}
	}
	if v := fc.TurnRetryBudget; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			fmt.Fprintf(os.Stderr, "dun: ignoring invalid turn_retry_budget %q in config\n", v)
		} else {
			turn, turnSet = d, true
		}
	}
	return request, turn, requestSet, turnSet
}
