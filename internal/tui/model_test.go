package tui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// A config from before providers is one provider; adding one keeps it.
func TestProviders_LegacyConfigIsOneProvider(t *testing.T) {
	c := dunconfig.DunConfig{URL: "https://llm.example.com", Key: "sk-1", Model: "m"}
	if got, ok := c.Active(); !ok || got.Name != "llm.example.com" || got.Key != "sk-1" {
		t.Fatalf("legacy active = %+v", got)
	}
	c.PutProvider(dunconfig.ProviderConfig{Name: "openrouter", URL: "https://openrouter.ai/api/v1", Key: "sk-or"})
	if len(c.Providers) != 2 || c.ActiveName() != "llm.example.com" {
		t.Fatalf("add must keep the legacy provider active: %+v", c.Providers)
	}
	if p, ok := c.ProviderAt("https://openrouter.ai/api/v1/"); !ok || p.Key != "sk-or" {
		t.Errorf("providerAt ignores a trailing slash; got %+v %v", p, ok)
	}
	c.Use(c.Providers[1], "anthropic/x")
	if c.ActiveName() != "openrouter" || c.URL != "https://openrouter.ai/api/v1" || c.Key != "sk-or" || c.Model != "anthropic/x" {
		t.Errorf("use must set the default and the top-level fields: %+v", c)
	}
	if !c.RemoveProvider("llm.example.com") || len(c.Providers) != 1 {
		t.Errorf("remove: %+v", c.Providers)
	}
}

func pickerWith(rows ...modelRow) tuiModel {
	m := newTUIModel(nil, ".")
	m.openModelPicker("")
	m.modelRows = rows
	return m
}

func pick(m tuiModel, keys ...string) tuiModel {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "down", "up", "tab", "shift+tab", "enter", "esc":
			msg = map[string]tea.KeyPressMsg{"down": {Code: tea.KeyDown}, "up": {Code: tea.KeyUp},
				"tab": {Code: tea.KeyTab}, "shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
				"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}}[k]
		case "ctrl+b":
			msg = tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
		default:
			msg = runesKey([]rune(k))
		}
		nm, _ := m.updateModelPicking(msg)
		m = nm.(tuiModel)
	}
	return m
}

// Every typed word must appear, in any order, in "provider model".
func TestModelPicker_SearchMatchesEveryWord(t *testing.T) {
	m := pickerWith(
		modelRow{"local", "qwen3-coder-30b"},
		modelRow{"openrouter", "qwen/qwen3-coder"},
		modelRow{"openrouter", "anthropic/claude-sonnet-5-5"},
		modelRow{"corp", "claude-sonnet-5-5"},
	)
	m = pick(m, "s", "o", "n", "n", "e", "t", " ", "o", "p", "e", "n")
	got := m.filteredModels()
	if len(got) != 1 || got[0].id != "anthropic/claude-sonnet-5-5" {
		t.Fatalf("'sonnet open' → %v", got)
	}
	m.models.query.SetValue("QWEN")
	if n := len(m.filteredModels()); n != 2 {
		t.Errorf("search ignores case: %d rows", n)
	}
	if v := stripANSI(m.modelPanel()); !strings.Contains(v, "openrouter") || !strings.Contains(v, "qwen/qwen3-coder") {
		t.Errorf("panel lacks the provider column:\n%s", v)
	}
}

// Rows from a provider that answers later merge in, provider order first,
// and the cursor stays on the row it was on.
func TestModelPicker_LateProviderKeepsTheSelection(t *testing.T) {
	m := pickerWith()
	m.modelPending = 2
	m.addModelRows(modelFetchMsg{provider: "b", ids: []string{"y", "x"}})
	m = pick(m, "down")
	if r, _ := m.selectedModel(); r.id != "y" {
		t.Fatalf("selected %v", r)
	}
	m.addModelRows(modelFetchMsg{provider: "a", ids: []string{"z"}})
	if r, _ := m.selectedModel(); r.id != "y" {
		t.Errorf("a late answer moved the cursor to %v", r)
	}
	m.addModelRows(modelFetchMsg{provider: "c", err: "no model list"})
	if m.modelPending != 0 || len(m.modelErrs) != 1 {
		t.Errorf("pending %d, errs %v", m.modelPending, m.modelErrs)
	}
}

// The form validates, saves the provider and opens the picker on it.
func TestProviderForm_SavesAndSearchesTheNewProvider(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	m := newTUIModel(nil, ".")
	m.openProviderForm(nil)
	m = pick(m, "openrouter.ai", "enter")
	if m.providerStep != fieldAddr || m.providerErr == "" {
		t.Fatal("a URL without a scheme must be refused")
	}
	m.providerFields[fieldAddr].SetValue("")
	m = pick(m, "https://openrouter.ai/api/v1/", "enter")
	if got := m.providerFields[fieldName].Value(); got != "openrouter" || m.providerStep != fieldKey {
		t.Fatalf("the name is filled in from the address and not asked: %q (step %d)", got, m.providerStep)
	}
	m = pick(m, "sk-or-1", "enter")
	m.loginChecked(loginCheckedMsg{models: modelFetchMsg{provider: m.providerChecking, ids: []string{"x"}}})
	if m.providerForm || !m.modelPicking || m.models.query.Value() != "" { // the only service: no filter
		t.Fatalf("want the picker filtered to the new provider; form=%v picking=%v q=%q",
			m.providerForm, m.modelPicking, m.models.query.Value())
	}
	p, ok := dunconfig.LoadConfig().ProviderAt("https://openrouter.ai/api/v1")
	if !ok || p.Name != "openrouter" || p.Key != "sk-or-1" {
		t.Errorf("saved %+v %v", p, ok)
	}
	if c := dunconfig.LoadConfig(); len(c.Providers) != 1 || c.ActiveName() != "openrouter" {
		t.Errorf("the first login is the only provider and the default: %+v", c.Providers)
	}
}

// No built-in provider: an empty config is logged out, and the provider
// operations every client uses log in, switch and log out.
func TestApplyProviderOp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if ps := dunconfig.LoadConfig().ProviderList(); len(ps) != 0 {
		t.Fatalf("an empty config must have no provider (no built-in fallback): %+v", ps)
	}
	if _, ok := dunconfig.LoadConfig().Active(); ok {
		t.Fatal("an empty config must be logged out")
	}
	do := func(op dunconfig.ProviderOp) string {
		t.Helper()
		msg, err := dunconfig.ApplyProviderOp(op)
		if err != nil {
			t.Fatalf("%+v: %v", op, err)
		}
		if strings.Contains(msg, "sk-") {
			t.Fatalf("a key in the answer: %q", msg)
		}
		return msg
	}
	// The first login is the default, bearer optional, model not yet chosen.
	do(dunconfig.ProviderOp{Op: "login", Name: "local", URL: "http://127.0.0.1:8080/"})
	if c := dunconfig.LoadConfig(); c.ActiveName() != "local" || c.URL != "http://127.0.0.1:8080" || c.Key != "" || c.Model != "" {
		t.Fatalf("first login: %+v", c)
	}
	do(dunconfig.ProviderOp{Op: "login", Name: "corp", URL: "https://litellm.corp.example/v1/", Key: "sk-corp"})
	if c := dunconfig.LoadConfig(); c.ActiveName() != "local" || c.Providers[1].Kind != dunconfig.ProviderOpenAI {
		t.Fatalf("a second login must not take the default: %+v", c)
	}
	do(dunconfig.ProviderOp{Op: "use", Name: "corp", Model: "gpt-x"})
	if c := dunconfig.LoadConfig(); c.ActiveName() != "corp" || c.URL != "https://litellm.corp.example/v1" || c.Model != "gpt-x" {
		t.Fatalf("use: %+v", c)
	}
	// Logging in again with no key keeps it; the default follows the new URL.
	do(dunconfig.ProviderOp{Op: "login", Name: "corp", URL: "https://litellm2.corp.example"})
	if c := dunconfig.LoadConfig(); c.URL != "https://litellm2.corp.example" || c.Key != "sk-corp" || c.Model != "gpt-x" {
		t.Fatalf("login again: %+v", c)
	}
	// Logging out of the default moves it, with no model until one is picked.
	if msg := do(dunconfig.ProviderOp{Op: "logout", Name: "corp"}); !strings.Contains(msg, "local") {
		t.Errorf("logout answer: %q", msg)
	}
	if c := dunconfig.LoadConfig(); c.ActiveName() != "local" || c.Model != "" {
		t.Fatalf("after logging out of the default: %+v", c)
	}
	// Logging out of the last leaves no provider at all.
	do(dunconfig.ProviderOp{Op: "logout", Name: "local"})
	if c := dunconfig.LoadConfig(); len(c.ProviderList()) != 0 || c.URL != "" || c.Key != "" || c.Model != "" {
		t.Fatalf("after the last logout: %+v", c)
	}
	for _, bad := range []dunconfig.ProviderOp{{Op: "logout", Name: "nope"}, {Op: "login", Name: "a b", URL: "https://x"},
		{Op: "login", Name: "x", URL: "x.example"}, {Op: "login", Name: "x", URL: "https://x", Kind: "anthropic"},
		{Op: "use", Name: "nope", Model: "m"}, {Op: "add", Name: "x", URL: "https://x"}} {
		if _, err := dunconfig.ApplyProviderOp(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// A failed listing says why; a base ending in /v1 (LiteLLM) still lists.
func TestListModelsSaysWhy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			http.Error(w, `{"error":"invalid key"}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-x"}]}`))
	}))
	defer srv.Close()
	if ids, why := dunconfig.ListModels(srv.URL+"/v1", "good"); len(ids) != 1 || why != "" {
		t.Errorf("a /v1 base: %v %q", ids, why)
	}
	if _, why := dunconfig.ListModels(srv.URL, "bad"); !strings.Contains(why, "401") || !strings.Contains(why, "invalid key") {
		t.Errorf("why = %q", why)
	}
}

// /login under a saved name: the name is fixed, the URL is filled in, an
// empty key keeps the saved one.
func TestProviderForm_LoginAgainKeepsTheKey(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if err := dunconfig.SaveConfig(dunconfig.DunConfig{URL: "https://old.example.com", Key: "sk-old", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(nil, ".")
	loginSlash(&m, []string{"old.example.com"})
	if !m.providerForm || m.providerEdit != "old.example.com" || m.providerStep != fieldAddr || m.providerFields[fieldAddr].Value() != "https://old.example.com" {
		t.Fatalf("edit form: form=%v edit=%q step=%d url=%q", m.providerForm, m.providerEdit, m.providerStep, m.providerFields[fieldAddr].Value())
	}
	m.providerFields[fieldAddr].SetValue("")
	m = pick(m, "https://new.example.com", "enter")
	if m.providerStep != fieldKey || m.providerFields[fieldName].Value() != "old.example.com" {
		t.Fatalf("the fixed name is stepped over and kept: step %d name %q", m.providerStep, m.providerFields[fieldName].Value())
	}
	m = pick(m, "enter")
	if m.providerChecking == "" { // asking the service for its models
		t.Fatalf("not checked: %q", m.providerErr)
	}
	if c := dunconfig.LoadConfig(); c.URL != "https://old.example.com" {
		t.Fatalf("saved before the check: %q", c.URL)
	}
	m.loginChecked(loginCheckedMsg{models: modelFetchMsg{provider: m.providerChecking, ids: []string{"m"}}})
	if c := dunconfig.LoadConfig(); c.URL != "https://new.example.com" || c.Key != "sk-old" || c.ActiveName() != "old.example.com" {
		t.Errorf("after login again: url=%q key kept=%v active=%q", c.URL, c.Key == "sk-old", c.ActiveName())
	}
}

// Several services: the list opens on the one in use, tab moves to the next
// and then to every service, and typing another one's name finds its models
// from anywhere (USER 2026-11-04).
func TestModelPicker_OpensOnTheProviderInUse(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	cfg := dunconfig.DunConfig{Providers: []dunconfig.ProviderConfig{
		{Name: "corp", URL: "http://127.0.0.1:1/corp"}, {Name: "home", URL: "http://127.0.0.1:1/home"}}}
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(nil, ".")
	m.provider, m.model = "home", "h1"
	m.openModelPicker("")
	m.addModelRows(modelFetchMsg{provider: "corp", ids: []string{"c1", "c2"}})
	m.addModelRows(modelFetchMsg{provider: "home", ids: []string{"h1"}})
	ids := func() (out []string) {
		for _, r := range m.filteredModels() {
			out = append(out, r.id)
		}
		return out
	}
	if got := strings.Join(ids(), " "); got != "h1" {
		t.Fatalf("opened on %q; want home's models only", got)
	}
	if head := strings.Split(stripANSI(m.modelPanel()), "\n")[0]; head != "pick a model  on home · tab: 2 services" {
		t.Errorf("heading %q", head)
	}
	m = pick(m, "tab")
	if got := strings.Join(ids(), " "); got != "c1 c2 h1" {
		t.Errorf("after home, tab lists every service: %q", got)
	}
	m = pick(m, "tab")
	if got := strings.Join(ids(), " "); got != "c1 c2" || m.modelScope != "corp" {
		t.Errorf("then corp: %q (%s)", got, m.modelScope)
	}
	m = pick(m, "shift+tab", "shift+tab", "corp")
	if got := strings.Join(ids(), " "); m.modelScope != "home" || got != "c1 c2" {
		t.Errorf("typing another service's name widens the list: scope %s, %q", m.modelScope, got)
	}
}

// /model lists every role with its model, provider and where it came from:
// a flag the client started with, the config's facets, an old field, a
// default; a session-only pick of main says so.
func TestModelSlash_ListsEveryFacetAndItsSource(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("DUN_MODEL", "")
	cfg := dunconfig.DunConfig{Provider: "work", VisionModel: "old-vl",
		Providers: []dunconfig.ProviderConfig{{Name: "work", URL: "http://127.0.0.1:1/w", Key: "sk-secret"}, {Name: "fast", URL: "http://127.0.0.1:1/f"}},
		Facets:    map[string]dunconfig.Facet{dunconfig.FacetMain: {Provider: "work", Model: "chat"}, "typo": {Model: "x"}}}
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(nil, ".")
	m.opts.Flags = dunconfig.Overrides{dunconfig.FacetChild: {Provider: "fast", Model: "kid"}}
	m.provider, m.url, m.model = "work", "http://127.0.0.1:1/w", "chat"
	m.openRoles(0)
	all := stripANSI(m.rolesPanel())
	for _, want := range []string{
		"main      chat on work · config",
		"high      no model: the child default · default",
		"vision    old-vl on work · config, old field",
		"embed     local-nomic-embed-text on work · default",
		"segment   off · default",
		"identity  off · default",
		"facets.typo: not a role",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("listing\n%s\nmissing %q", all, want)
		}
	}
	if strings.Contains(all, "sk-secret") {
		t.Fatal("a key in /model's listing")
	}
	m.model = "other" // a /model --session pick
	if all := stripANSI(m.rolesPanel()); !strings.Contains(all, "main      other on work · session") {
		t.Errorf("session pick:\n%s", all)
	}
}

// /model use <facet> <provider>/<model> saves that role to facets; with no
// facet, it is main, and /model use <provider> <id> still works.
func TestModelSlash_UsePerFacet(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	cfg := dunconfig.DunConfig{Provider: "work",
		// Named gateways: these honour zero retention, so a switch is not asked
		// about (zdrconfirm_test.go is).
		Providers: []dunconfig.ProviderConfig{{Name: "work", URL: "http://llm/w", Gateway: "provider-fields"}, {Name: "fast", URL: "http://llm/f", Gateway: "provider-fields"}}}
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(&dunProc{stdin: discardWC{}}, "/ws")
	m.provider, m.url = "work", "http://llm/w"

	modelSlash(&m, []string{"use", "child", "fast/kid"})
	modelSlash(&m, []string{"use", "vision", "fast/qwen-vl"})
	modelSlash(&m, []string{"use", "embed", "e5"}) // no provider: the active one
	c := dunconfig.LoadConfig()
	if f := c.Facets; f["child"] != (dunconfig.Facet{Provider: "fast", Model: "kid"}) ||
		f["vision"] != (dunconfig.Facet{Provider: "fast", Model: "qwen-vl"}) || f["embed"] != (dunconfig.Facet{Model: "e5"}) {
		t.Fatalf("facets saved: %+v", f)
	}
	if !strings.Contains(stripANSI(convoText(m)), "child: kid on fast · saved") {
		t.Errorf("notice:\n%s", stripANSI(convoText(m)))
	}

	modelSlash(&m, []string{"use", "fast/chat-fast"})
	c = dunconfig.LoadConfig()
	if c.Facets["main"] != (dunconfig.Facet{Provider: "fast", Model: "chat-fast"}) || c.Provider != "fast" || m.model != "chat-fast" {
		t.Fatalf("use <provider>/<model> is main: %+v, running %s", c.Facets, m.model)
	}
	modelSlash(&m, []string{"use", "work", "chat"})
	if c := dunconfig.LoadConfig(); c.Facets["main"] != (dunconfig.Facet{Provider: "work", Model: "chat"}) || m.model != "chat" {
		t.Fatalf("use <provider> <id>: %+v", c.Facets)
	}
	modelSlash(&m, []string{"use", "child", "fast/x", "--session"})
	if c := dunconfig.LoadConfig(); c.Facets["child"].Model != "kid" {
		t.Fatal("--session saved a child facet")
	}
}

// A reply to an earlier picker (esc to the roles window, enter another role)
// is dropped: it must not add rows or count against the new picker's pending.
func TestModelPicker_StaleFetchReplyIsDropped(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	cfg := dunconfig.DunConfig{Providers: []dunconfig.ProviderConfig{
		{Name: "corp", URL: "http://127.0.0.1:1/corp"}, {Name: "home", URL: "http://127.0.0.1:1/home"}}}
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(nil, ".")
	m.openModelPicker("")
	first := m.modelGen
	m.openRoles(0)
	m.openModelPicker("")
	if m.modelGen == first {
		t.Fatal("generation not bumped")
	}
	nm, _ := m.Update(modelFetchMsg{provider: "corp", gen: first, ids: []string{"old"}})
	m = nm.(tuiModel)
	if len(m.modelRows) != 0 || m.modelPending != 2 {
		t.Fatalf("stale reply landed: rows %v pending %d", m.modelRows, m.modelPending)
	}
	nm, _ = m.Update(modelFetchMsg{provider: "corp", gen: m.modelGen, ids: []string{"new"}})
	m = nm.(tuiModel)
	if len(m.modelRows) != 1 || m.modelPending != 1 {
		t.Fatalf("current reply: rows %v pending %d", m.modelRows, m.modelPending)
	}
}

// tab needs two services; ctrl+a logs in when nobody is, else adds a service.
func TestModelPicker_HintFitsTheServices(t *testing.T) {
	save := func(names ...string) tuiModel {
		t.Setenv("DUN_HOME", t.TempDir())
		var cfg dunconfig.DunConfig
		for _, n := range names {
			cfg.Providers = append(cfg.Providers, dunconfig.ProviderConfig{Name: n, URL: "http://127.0.0.1:1/" + n})
		}
		if err := dunconfig.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
		m := newTUIModel(nil, ".")
		m.openModelPicker("")
		return m
	}
	for _, c := range []struct {
		names []string
		tab   bool
		ctrlA string
	}{
		{nil, false, "ctrl+a log in"},
		{[]string{"one"}, false, "ctrl+a add a service"},
		{[]string{"one", "two"}, true, "ctrl+a add a service"},
	} {
		h := save(c.names...).modelHint()
		if got := strings.Contains(h, "tab next service"); got != c.tab {
			t.Errorf("%v: tab hint %v in %q", c.names, got, h)
		}
		if !strings.Contains(h, c.ctrlA) {
			t.Errorf("%v: want %q in %q", c.names, c.ctrlA, h)
		}
		if len(c.names) > 0 && strings.Contains(h, "log in") {
			t.Errorf("%v: signed in but hint says log in: %q", c.names, h)
		}
	}
}
