package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/textfmt"
)

// Argument completion in the "/" palette.
//
// The palette completes command names; once the input is "/<cmd> " and the
// command has a completer, it lists the argument's choices instead: ↑/↓
// select, tab completes "/<cmd> <value> ", enter runs "/<cmd> <value>". A
// completer gets everything after "/<cmd> " and returns nil when it has
// nothing to offer there (free text after a skill name, say); the palette
// then shows the command again, as it did before completion existed.

// argChoice is one value the argument can take. value replaces the whole
// text after "/<cmd> "; label is what is shown and matched (the last word
// of value, usually); hits are the label's matched rune indexes.
type argChoice struct {
	value, label, source, desc string
	hits                       []int
	// more: the choice wants a value typed after it (a flag), so enter
	// fills it in as tab does instead of running it.
	more bool
}

// argList is a completer's answer: the matches, best first, out of total
// candidates, counted as noun ("skills").
type argList struct {
	choices []argChoice
	total   int
	noun    string
}

type argCompleter func(m *tuiModel, arg string) *argList

// paletteWindow caps the palette's rows, commands or arguments; the
// selection scrolls within it (the model and session pickers do the same).
const paletteWindow = 10

// matchRank ranks a query against a name and a description, case-folded:
// 0 a name prefix, 1 a name substring, 2 the query's letters in order in the
// name, 3 a description substring. ok is false for no match. hits are the
// name's matched rune indexes. An empty query matches everything at 0.
func matchRank(query, name, desc string) (rank int, hits []int, ok bool) {
	q := []rune(strings.ToLower(query))
	if len(q) == 0 {
		return 0, nil, true
	}
	n := []rune(name)
	ln := make([]rune, len(n))
	for i, r := range n {
		ln[i] = unicode.ToLower(r)
	}
	span := func(at int) []int {
		h := make([]int, len(q))
		for i := range q {
			h[i] = at + i
		}
		return h
	}
	if at := runeIndex(ln, q); at == 0 {
		return 0, span(0), true
	} else if at > 0 {
		return 1, span(at), true
	}
	j := 0
	for i := 0; i < len(ln) && j < len(q); i++ {
		if ln[i] == q[j] {
			hits = append(hits, i)
			j++
		}
	}
	if j == len(q) {
		return 2, hits, true
	}
	if strings.Contains(strings.ToLower(desc), string(q)) {
		return 3, nil, true
	}
	return 0, nil, false
}

func runeIndex(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for k := range sub {
			if s[i+k] != sub[k] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// rankChoices filters cands by query and orders them by matchRank, keeping
// the given order within a rank.
func rankChoices(query string, cands []argChoice) []argChoice {
	type ranked struct {
		c    argChoice
		rank int
	}
	var rs []ranked
	for _, c := range cands {
		if r, hits, ok := matchRank(query, c.label, c.desc); ok {
			c.hits = hits
			rs = append(rs, ranked{c, r})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].rank < rs[j].rank })
	out := make([]argChoice, len(rs))
	for i, r := range rs {
		out[i] = r.c
	}
	return out
}

// skillChoices completes /skill's name. Free text after the name is not
// completed.
func skillChoices(m *tuiModel, arg string) *argList {
	// drop <name>: the skills the agent wears, when no skill is named drop.
	if q, ok := strings.CutPrefix(arg, "drop "); ok && !strings.ContainsAny(q, " \t\n") &&
		!slices.ContainsFunc(m.skills, func(s catalogSkill) bool { return s.Name == "drop" }) {
		var cands []argChoice
		for _, s := range m.skills {
			if s.Worn {
				cands = append(cands, argChoice{value: "drop " + s.Name, label: s.Name, source: s.Source + " · worn", desc: s.Description})
			}
		}
		return &argList{rankChoices(q, cands), len(cands), "worn skills"}
	}
	if strings.ContainsAny(arg, " \t\n") {
		return nil
	}
	cands := make([]argChoice, len(m.skills))
	for i, s := range m.skills {
		src := s.Source
		if s.UserOnly {
			src += " · yours to start"
		}
		if s.Worn {
			src += " · worn"
		}
		if s.Off {
			src += " · off"
		}
		cands[i] = argChoice{value: s.Name, label: s.Name, source: src, desc: s.Description}
	}
	return &argList{rankChoices(arg, cands), len(cands), "skills"}
}

// argFilled is the input after an argument choice is taken with tab: the
// command and the value, and a space for the next word — but not after a
// "provider/", which the model id continues.
func argFilled(cmd, value string) string {
	s := "/" + cmd + " " + value
	if strings.HasSuffix(value, "/") {
		return s
	}
	return s + " "
}

// modelChoices completes /model: its subcommands, then the role and the
// provider/model of "use", the role of "probe". The models are the picker's
// rows when it has fetched them; nothing is asked of a service here.
func modelChoices(m *tuiModel, arg string) *argList {
	words := strings.Fields(arg)
	q := ""
	if n := len(words); n > 0 && strings.TrimRight(arg, " \t\n") == arg {
		words, q = words[:n-1], words[n-1]
	}
	var cands []argChoice
	noun := "models"
	add := func(v, d string, more bool) {
		cands = append(cands, argChoice{value: v, label: v, desc: d, more: more})
	}
	// roles are the roles window's rows (roleOrder); probe takes no tier.
	roles := func(more, tiers bool) {
		noun = "roles"
		for _, f := range roleOrder {
			if tiers || !isTierRow(f) {
				cands = append(cands, argChoice{value: f, label: f, source: "role", desc: roleShort[f], more: more})
			}
		}
	}
	picks := func() {
		cfg := dunconfig.LoadConfig()
		saved := map[string]bool{}
		for _, p := range cfg.ProviderList() {
			saved[p.Name] = true
			add(p.Name+"/", "pick a model of "+p.Name, true)
		}
		// modelRows outlives the picker; a provider since logged out is not offered.
		for _, r := range m.modelRows {
			if saved[r.provider] {
				add(r.provider+"/"+r.id, "", false)
			}
		}
	}
	switch {
	case len(words) == 0:
		noun = "subcommands"
		add("use", "set a model: use [<role>] <provider>/<model-id>", true)
		add("probe", "what a role's model can do: probe [<role>]", true)
		add("caps", "what the model is known to do", false)
	case words[0] == "use" && len(words) == 1:
		roles(true, true)
		picks()
		noun = "roles and models"
	case words[0] == "use" && len(words) == 2 && (dunconfig.IsFacet(words[1]) || isTierRow(words[1])):
		picks()
	case words[0] == "probe" && len(words) == 1:
		roles(false, false)
	default:
		return nil
	}
	prefix := strings.Join(words, " ")
	if prefix != "" {
		prefix += " "
	}
	for i := range cands {
		cands[i].value = prefix + cands[i].value
	}
	return &argList{rankChoices(q, cands), len(cands), noun}
}

// mcpArgs is what each /mcp subcommand takes after it, position by
// position: a server id, a preset, a mode, a tool switch, a scope flag, or
// "" for free text (a tool name). The /rag and /lsp switches take a scope.
var mcpArgs = map[string][]string{
	"tools": {"id"}, "remove": {"id"}, "rm": {"id"}, "refresh": {"id"}, "login": {"id"}, "logout": {"id"}, "restart": {"id"},
	"on": {"id", "scope"}, "off": {"id", "scope"}, "unset": {"id", "unsetScope"},
	"mode": {"id", "mode", "scope"}, "via": {"id", "mode", "scope"}, "move": {"id", "mode", "scope"},
	"instance": {"id", "instance", "scope"},
	"toggle":   {"id", "", "tool", "scope"},
	"add":      {"preset"},
}

var srvArgs = map[string][]string{"on": {"scope"}, "off": {"scope"}, "unset": {"unsetScope"}}

// mcpArgCands are the candidates of one argument kind.
func mcpArgCands(m *tuiModel, kind string) ([]argChoice, string) {
	var out []argChoice
	add := func(v, d string) { out = append(out, argChoice{value: v, label: v, desc: d}) }
	switch kind {
	case "id":
		for _, id := range m.serverIDs {
			add(id, "")
		}
		return out, "servers"
	case "preset":
		for _, p := range mcpserver.Presets() {
			add(p.ID, p.Description)
		}
		return out, "presets"
	case "mode":
		add(mcpserver.Scripted, "bash reaches it through mcpx, schemas out of the prompt (the default)")
		add(mcpserver.Direct, "its tools also in the model's list, schemas in every request")
		add("unset", "clear this scope's mode")
		return out, "modes"
	case "instance":
		add(mcpserver.InstanceShared, "one connection in dund for every session (the default)")
		add(mcpserver.InstanceTree, "one connection in dund for this session and every session under it")
		add(mcpserver.InstanceAgent, "one more connection for each sub-agent")
		add("unset", "clear this scope's instance")
		return out, "instances"
	case "tool":
		add("on", "")
		add("off", "")
		add("unset", "clear this scope's switch")
		return out, "switches"
	case "scope", "unsetScope":
		if kind == "scope" {
			add("--global", "every workspace ($DUN_HOME/mcp.json)")
		}
		add("--project", "this project")
		add("--session", "this session (the default)")
		return out, "scopes"
	}
	return nil, ""
}

// positionalChoices completes the argument after a subcommand from kinds:
// the argument being typed is f's last word, or the next one when arg ends
// in a space.
func positionalChoices(m *tuiModel, arg string, kinds map[string][]string) *argList {
	f := strings.Fields(arg)
	trailing := strings.TrimRight(arg, " \t\n") != arg
	if len(f) == 0 {
		return nil
	}
	spec, ok := kinds[f[0]]
	if !ok {
		return nil
	}
	pos, q := len(f)-1, f[len(f)-1]
	if trailing {
		pos, q = len(f), ""
	}
	if pos == 0 || pos > len(spec) {
		return nil
	}
	cands, what := mcpArgCands(m, spec[pos-1])
	if cands == nil {
		return nil
	}
	prefix := strings.Join(f[:pos], " ") + " "
	for i := range cands {
		cands[i].value = prefix + cands[i].value
	}
	return &argList{rankChoices(q, cands), len(cands), what}
}

// engineChoices completes an engine command's first argument from the
// choices it declared. /mcp also completes the server id after a
// subcommand that takes one.
func engineChoices(c engineCmd) argCompleter {
	return func(m *tuiModel, arg string) *argList {
		switch c.name {
		case "mcp":
			if l := positionalChoices(m, arg, mcpArgs); l != nil {
				return l
			}
		}
		// An extension's slash command switches its server (it offers the
		// switch's actions): /rag on --project.
		if hasChoice(c, "auto") && hasChoice(c, "manual") {
			if l := positionalChoices(m, arg, srvArgs); l != nil {
				return l
			}
		}
		if strings.ContainsAny(arg, " \t\n") {
			return nil
		}
		cands := make([]argChoice, len(c.choices))
		for i, ch := range c.choices {
			cands[i] = argChoice{value: ch.value, label: ch.value, desc: ch.desc}
		}
		return &argList{rankChoices(arg, cands), len(cands), "choices"}
	}
}

func hasChoice(c engineCmd, v string) bool {
	for _, ch := range c.choices {
		if ch.value == v {
			return true
		}
	}
	return false
}

// completerFor is the completer of the command called name, or nil.
func (m tuiModel) completerFor(name string) argCompleter {
	if name == "skill" {
		return skillChoices
	}
	if name == "context" {
		return contextChoices
	}
	if name == "model" {
		return modelChoices
	}
	for _, c := range m.engineCmds {
		if c.name == name && len(c.choices) > 0 {
			return engineChoices(c)
		}
	}
	return nil
}

// resolveSlash is the command a typed name runs: the exact name, or the
// only one it is a prefix of (as runSlash dispatches).
func (m tuiModel) resolveSlash(name string) (slashCmd, bool) {
	var hit slashCmd
	n := 0
	skills := m.skillCmds()
	for _, c := range m.allSlash() {
		if c.Name == name {
			return c, true
		}
		if strings.HasPrefix(c.Name, name) && !skills[c.Name] {
			hit, n = c, n+1
		}
	}
	return hit, n == 1
}

// paletteArgs is the argument completion for the input, or ok=false for
// the command list: the input is "/<cmd> …" and that command's completer
// has something to offer there.
func (m tuiModel) paletteArgs() (cmd string, l *argList, ok bool) {
	v := m.input.Value()
	sp := strings.IndexAny(v, " \t\n")
	if !strings.HasPrefix(v, "/") || sp < 0 {
		return "", nil, false
	}
	c, found := m.resolveSlash(v[1:sp])
	if !found {
		return "", nil, false
	}
	comp := m.completerFor(c.Name)
	if comp == nil {
		return "", nil, false
	}
	l = comp(&m, strings.TrimLeft(v[sp:], " \t"))
	if l == nil {
		return "", nil, false
	}
	return c.Name, l, true
}

// paletteRows is how many rows the palette lists: its matches, commands or
// arguments.
func (m tuiModel) paletteRows() int {
	if _, l, ok := m.paletteArgs(); ok {
		return len(l.choices)
	}
	return len(m.paletteMatches())
}

// paletteRange is the window of n rows shown around the selection.
func paletteRange(sel, n int) (lo, hi int) {
	lo = max(0, sel-paletteWindow/2)
	hi = min(n, lo+paletteWindow)
	lo = max(0, hi-paletteWindow)
	return lo, hi
}

// hiName renders a choice's label with its matched characters bright.
func hiName(label string, hits []int) string {
	if len(hits) == 0 {
		return stCmd.Render(label)
	}
	on := map[int]bool{}
	for _, h := range hits {
		on[h] = true
	}
	var b strings.Builder
	for i, r := range []rune(label) {
		if on[i] {
			b.WriteString(stMatch.Render(string(r)))
		} else {
			b.WriteString(stCmd.Render(string(r)))
		}
	}
	return b.String()
}

// stMatch is a matched character in a completion.
var stMatch = lipgloss.NewStyle().Bold(true).Underline(true).Foreground(lipgloss.Color("214"))

// choiceLine is one choice in one row of width w: the name, its source
// dim, and the description cut to what is left.
func choiceLine(c argChoice, w int) string {
	line := hiName(c.label, c.hits)
	if c.source != "" {
		line += StDim.Render("  " + c.source)
	}
	if d := textfmt.OneLine(c.desc); d != "" {
		if room := w - lipgloss.Width(line) - 2; room > 1 {
			line += "  " + StDim.Render(ansi.Truncate(d, room, "…"))
		}
	}
	return line
}

// argPanel renders the argument choices: a window around the selection and
// the count.
func (m tuiModel) argPanel(cmd string, l *argList) string {
	lo, hi := paletteRange(m.paletteSel, len(l.choices))
	rows := make([]string, 0, hi-lo+1)
	w := max(20, m.w-2)
	for i := lo; i < hi; i++ {
		line := choiceLine(l.choices[i], w)
		if i == m.paletteSel {
			rows = append(rows, addGutter(line, "▎ ", stSel))
		} else {
			rows = append(rows, addGutter(line, "  ", lipgloss.NewStyle()))
		}
	}
	count := fmt.Sprintf("  %d of %d %s", len(l.choices), l.total, l.noun)
	if len(l.choices) == 0 {
		count = fmt.Sprintf("  no match among %d %s", l.total, l.noun)
	} else if lo > 0 || hi < len(l.choices) {
		count += fmt.Sprintf(" · %d-%d shown", lo+1, hi)
	}
	rows = append(rows, StDim.Render(count+" · /"+cmd))
	return strings.Join(rows, "\n")
}

// contextChoices completes /context: "config", then its flags with the
// value each has now (USER 2026-10-26: /context config opens a picker).
func contextChoices(m *tuiModel, arg string) *argList {
	f := strings.Fields(arg)
	// "config" still being typed: it alone, so enter opens the picker.
	if len(f) == 0 || (len(f) == 1 && !strings.HasSuffix(arg, " ") && strings.HasPrefix("config", f[0])) {
		return &argList{choices: []argChoice{{value: "config", label: "config",
			desc: "the window, the reply's buffer, tool-result stubs and the recap reminder, saved for this model"}}, total: 1, noun: "settings"}
	}
	if f[0] != "config" {
		return nil
	}
	if len(f) > 1 && f[1] == "loops" {
		return loopsChoices(f, strings.HasSuffix(arg, " "))
	}
	// The list is for choosing a flag: none right after one (its value is
	// typed) or while a value is typed (enter runs the line as it is).
	last, ended := f[len(f)-1], strings.HasSuffix(arg, " ")
	prefix := ""
	switch {
	case ended && strings.HasPrefix(last, "--") && len(f) > 1:
		return nil
	case !ended && len(f) > 1 && !strings.HasPrefix(last, "-"):
		return nil
	case !ended && len(f) > 1:
		prefix = last // a flag being typed: the ones it begins
	}
	num := func(k string) string {
		if v, ok := m.ctxSettings[k].(float64); ok && v > 0 {
			return fmt.Sprintf("%d", int(v))
		}
		return "unknown"
	}
	money := func(k string) string {
		if v, ok := m.ctxSettings[k].(float64); ok && v > 0 {
			return fmt.Sprintf("%g", v)
		}
		return "unset"
	}
	max := num("max")
	if from, _ := m.ctxSettings["maxFrom"].(string); from != "" {
		max += " (" + from + ")"
	}
	flags := []argChoice{
		{value: "--max", label: "--max", desc: "the context window, tokens · now " + max},
		{value: "--compact-buffer", label: "--compact-buffer", desc: "room kept for the reply; compaction starts past it · now " + num("compactBuffer")},
		{value: "--tool-lod", label: "--tool-lod", desc: "an older tool result over this many characters is stubbed · now " + num("toolLod")},
		{value: "--recap-nudge", label: "--recap-nudge", desc: "conversation tokens before the recap reminder · now " + num("recapNudge")},
		{value: "--ceiling", label: "--ceiling", desc: "the prompt's quality ceiling; shaping targets min(window − reserve, ceiling) · now " + num("ceiling")},
		{value: "--budget", label: "--budget", desc: "per-model spend budget; the run stops when spend reaches it · now " + money("budget")},
	}
	done := f[1:]
	if prefix != "" {
		done = f[1 : len(f)-1]
	}
	var out []argChoice
	for _, c := range flags {
		if slices.Contains(done, c.value) || !strings.HasPrefix(c.value, prefix) {
			continue
		}
		c.value = strings.Join(append(append([]string{"config"}, done...), c.value), " ")
		c.more = true
		out = append(out, c)
	}
	if prefix == "" && len(done) == 0 {
		out = append(out, argChoice{value: "config loops", label: "loops", more: true,
			desc: "loop detection in the model's replies: alone says what it has found; saved for every session"})
	}
	return &argList{choices: out, total: len(flags) + 1, noun: "settings"}
}

// loopsChoices completes /context config loops: the mode words and the two
// knobs, each with what it does. f is the line's words, f[:2] "config loops".
func loopsChoices(f []string, ended bool) *argList {
	rows := []argChoice{
		{value: "off", desc: "only the guard on the same bytes back to back"},
		{value: "count", desc: "find loops and count them; cut nothing the guard would not"},
		{value: "cut", desc: "cut a reply that continues a loop, which retries it"},
		{value: "tolerance", desc: "the loop count that cuts: tolerance N or default", more: true},
		{value: "tools", desc: "the same for tool calls: tools N, count or default", more: true},
	}
	q := ""
	switch {
	case len(f) == 2 && ended:
	case len(f) == 3 && !ended:
		q = f[2]
	default:
		return nil
	}
	for i := range rows {
		rows[i].label = rows[i].value
		rows[i].value = "config loops " + rows[i].value
	}
	var out []argChoice
	for _, r := range rows {
		if strings.HasPrefix(r.label, q) {
			out = append(out, r)
		}
	}
	return &argList{choices: out, total: len(rows), noun: "settings"}
}
