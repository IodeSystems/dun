package argv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// ErrHelp is returned by Parse when --help (or -h) was asked. The caller
// prints Help.
var ErrHelp = errors.New("help requested")

// UsageError is a bad command line. The caller exits 2.
type UsageError struct {
	Msg   string
	Usage string
}

func (e *UsageError) Error() string {
	if e.Usage == "" {
		return e.Msg
	}
	return e.Msg + "\n" + e.Usage
}

// Parse reads args (the flags after the tool name) into the tool's JSON
// arguments and validates them against doc's input schema. stdin serves
// "-" values and may be nil.
func Parse(doc schema.Doc, args []string, stdin io.Reader) (json.RawMessage, error) {
	return ParseCmd(doc.Name, doc, args, stdin)
}

// ParseCmd is Parse with cmd as the command words used in usage lines.
func ParseCmd(cmd string, doc schema.Doc, args []string, stdin io.Reader) (json.RawMessage, error) {
	r, err := ParseWith(doc, args, stdin, Options{Cmd: cmd})
	return r.Args, err
}

// ParseWith is Parse with the forms of Options. With Options.Stdin set,
// stdin must be nil unless it holds data (a file or a pipe, not a
// terminal): it is read when no "-" took it.
func ParseWith(doc schema.Doc, args []string, stdin io.Reader, o Options) (Parsed, error) {
	if o.Cmd == "" {
		o.Cmd = doc.Name
	}
	t := buildTable(doc, o)
	if err := t.checkOptions(); err != nil {
		return Parsed{}, err
	}
	p := &parser{t: t, cmd: o.Cmd, stdin: stdin, seen: map[string]bool{}, lists: map[string][]any{}, flags: map[string]any{}, globals: map[string]string{}}
	args2, err := p.run(args)
	return Parsed{Args: args2, Globals: p.globals}, err
}

type parser struct {
	t         *table
	cmd       string
	stdin     io.Reader
	stdinUsed bool
	seen      map[string]bool
	lists     map[string][]any
	flags     map[string]any
	globals   map[string]string
	pos       []string
}

func (p *parser) fail(format string, a ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, a...), Usage: p.usage()}
}

func (p *parser) usage() string {
	return "usage: " + p.t.usageLine(p.cmd) + "  (--help lists them)"
}

func (p *parser) readStdin(what string) (string, error) {
	if p.stdin == nil {
		return "", p.fail("%s: - needs stdin, and there is none", what)
	}
	if p.stdinUsed {
		return "", p.fail("%s: stdin already read by an earlier -", what)
	}
	p.stdinUsed = true
	b, err := io.ReadAll(p.stdin)
	if err != nil {
		return "", p.fail("%s: reading stdin: %v", what, err)
	}
	return string(b), nil
}

func (p *parser) run(args []string) (json.RawMessage, error) {
	var fileLayer, jsonLayer map[string]any
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--help" || a == "-h" || (a == "help" && len(args) == 1) {
			return nil, ErrHelp
		}
		if len(p.t.o.Positional) > 0 && a == "--" {
			p.pos = append(p.pos, args[i+1:]...)
			break
		}
		if len(p.t.o.Positional) > 0 && !strings.HasPrefix(a, "--") {
			p.pos = append(p.pos, a)
			continue
		}
		if !strings.HasPrefix(a, "--") || a == "--" {
			return nil, p.fail("unexpected argument %q (flags only; a value that starts with -- goes after its flag)", a)
		}
		name, val, hasVal := strings.Cut(a[2:], "=")
		need := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", p.fail("--%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		if p.t.global(name) {
			v, err := need()
			if err != nil {
				return nil, err
			}
			p.globals[name] = v
			continue
		}
		switch name {
		case "json", "args-file":
			v, err := need()
			if err != nil {
				return nil, err
			}
			if p.seen[name] {
				return nil, p.fail("--%s given twice", name)
			}
			p.seen[name] = true
			m, err := p.objectArg("--"+name, v, name == "args-file")
			if err != nil {
				return nil, err
			}
			if name == "json" {
				jsonLayer = m
			} else {
				fileLayer = m
			}
			continue
		}
		f, asJSON, ok := p.lookup(name)
		if !ok {
			return nil, p.fail("unknown flag --%s%s", name, p.suggest(name))
		}
		if f == nil { // --no-x
			base := p.t.byName[name[3:]]
			if hasVal {
				return nil, p.fail("--%s takes no value", name)
			}
			if err := p.setOnce(base.name, base, false); err != nil {
				return nil, err
			}
			continue
		}
		switch {
		case asJSON:
			v, err := need()
			if err != nil {
				return nil, err
			}
			x, err := p.jsonValue("--"+name, v)
			if err != nil {
				return nil, err
			}
			if err := p.setOnce(name, f, x); err != nil {
				return nil, err
			}
		case f.kind == kObject:
			return nil, p.fail("--%s is an object: set its fields (--%s.<field>) or use --%s-json", name, name, name)
		case f.kind == kJSON:
			return nil, p.fail("--%s takes JSON: use --%s-json '<json>'", name, name)
		case f.kind == kBool && !hasVal:
			if err := p.setOnce(name, f, true); err != nil {
				return nil, err
			}
		default:
			v, err := need()
			if err != nil {
				return nil, err
			}
			if v == "-" {
				if v, err = p.readStdin("--" + name); err != nil {
					return nil, err
				}
			}
			if f.kind == kList {
				if err := p.addList(name, f, v); err != nil {
					return nil, err
				}
				continue
			}
			x, err := p.scalar("--"+name, f, v)
			if err != nil {
				return nil, err
			}
			if err := p.setOnce(name, f, x); err != nil {
				return nil, err
			}
		}
	}
	for name, l := range p.lists {
		set(p.flags, p.t.byName[name].path, l)
	}
	if err := p.positional(); err != nil {
		return nil, err
	}
	if err := p.fromStdin(); err != nil {
		return nil, err
	}
	merged := map[string]any{}
	for _, l := range []map[string]any{fileLayer, jsonLayer, p.flags} {
		deepMerge(merged, l)
	}
	if miss := p.missing(p.t.root, merged, ""); len(miss) > 0 {
		return nil, p.fail("missing required: %s", strings.Join(miss, ", "))
	}
	if p.t.schema != nil {
		if errs := p.t.schema.Validate(merged); len(errs) > 0 {
			var b strings.Builder
			b.WriteString("invalid arguments:")
			for i, e := range errs {
				if i == 5 {
					fmt.Fprintf(&b, "\n  … %d more", len(errs)-5)
					break
				}
				b.WriteString("\n  " + e.Error())
			}
			return nil, p.fail("%s", b.String())
		}
	}
	return json.Marshal(merged)
}

// lookup finds the flag for --name. f is nil for --no-x (base is then
// byName[name[3:]]). asJSON is true for --x-json.
func (p *parser) lookup(name string) (f *flag, asJSON, ok bool) {
	if f, ok := p.t.byName[name]; ok {
		return f, false, true
	}
	if p.t.o.DashNames && strings.Contains(name, "_") {
		return p.lookup(strings.ReplaceAll(name, "_", "-"))
	}
	if base, cut := strings.CutSuffix(name, "-json"); cut {
		if f, ok := p.t.byName[base]; ok {
			return f, true, true
		}
	}
	if base, cut := strings.CutPrefix(name, "no-"); cut {
		if f, ok := p.t.byName[base]; ok && f.kind == kBool {
			return nil, false, true
		}
	}
	return nil, false, false
}

func (p *parser) setOnce(name string, f *flag, v any) error {
	if p.seen[name] {
		return p.fail("--%s given twice", name)
	}
	p.seen[name] = true
	deepMerge(p.flags, nested(f.path, v))
	return nil
}

func (p *parser) addList(name string, f *flag, v string) error {
	parts := []string{v}
	if f.listSplits() {
		parts = nil
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				parts = append(parts, s)
			}
		}
	}
	for _, s := range parts {
		x, err := p.scalar("--"+name, f.item, s)
		if err != nil {
			return err
		}
		p.lists[f.name] = append(p.lists[f.name], x)
	}
	return nil
}

// scalar converts one text value for a scalar or enum flag.
func (p *parser) scalar(what string, f *flag, s string) (any, error) {
	switch f.kind {
	case kString:
		return s, nil
	case kInt:
		t := strings.TrimSpace(s)
		if _, err := strconv.ParseInt(t, 10, 64); err != nil {
			return nil, p.fail("%s: %q is not an integer", what, s)
		}
		return json.Number(t), nil
	case kNum:
		t := strings.TrimSpace(s)
		if _, err := strconv.ParseFloat(t, 64); err != nil || !json.Valid([]byte(t)) {
			return nil, p.fail("%s: %q is not a number", what, s)
		}
		return json.Number(t), nil
	case kBool:
		switch strings.TrimSpace(s) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, p.fail("%s: %q is not true or false", what, s)
	case kEnum:
		t := s
		for _, raw := range f.enum {
			if literalText(raw) == t || literalText(raw) == strings.TrimSpace(t) {
				return decode(raw), nil
			}
		}
		var allowed []string
		for _, raw := range f.enum {
			allowed = append(allowed, clean(literalText(raw), false))
		}
		return nil, p.fail("%s: %q is not one of %s", what, s, strings.Join(allowed, "|"))
	}
	return nil, p.fail("%s: internal: no scalar form", what)
}

func decode(raw []byte) any {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	_ = d.Decode(&v)
	return v
}

func (p *parser) jsonValue(what, s string) (any, error) {
	if s == "-" {
		var err error
		if s, err = p.readStdin(what); err != nil {
			return nil, err
		}
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, p.fail("%s: not JSON: %v", what, err)
	}
	if d.More() {
		return nil, p.fail("%s: trailing text after the JSON value", what)
	}
	return v, nil
}

// objectArg reads a --json value or an --args-file path into an object.
func (p *parser) objectArg(what, v string, file bool) (map[string]any, error) {
	text := v
	switch {
	case v == "-":
		var err error
		if text, err = p.readStdin(what); err != nil {
			return nil, err
		}
	case file:
		b, err := os.ReadFile(v)
		if err != nil {
			return nil, p.fail("%s: %v", what, err)
		}
		text = string(b)
	}
	x, err := p.jsonValue(what, text)
	if err != nil {
		return nil, err
	}
	m, ok := x.(map[string]any)
	if !ok {
		return nil, p.fail("%s: want a JSON object", what)
	}
	return m, nil
}

// missing lists the required flags that merged has no value for.
func (p *parser) missing(o *schema.Object, val map[string]any, prefix string) []string {
	if o == nil {
		return nil
	}
	var out []string
	for _, pr := range o.Props {
		name := prefix + pr.Name
		v, present := val[pr.Name]
		f := p.t.byPath[name]
		if pr.Required && !present {
			out = append(out, p.writeAs(name, f, pr.Name))
			continue
		}
		if m, ok := v.(map[string]any); ok && f != nil && f.kind == kObject {
			out = append(out, p.missing(f.node.(*schema.Object), m, name+".")...)
		}
	}
	return out
}

func (p *parser) writeAs(name string, f *flag, prop string) string {
	switch {
	case f == nil && prop == p.t.o.Stdin && p.t.o.StdinOnly:
		return fmt.Sprintf("%q (on stdin)", prop)
	case f == nil:
		return fmt.Sprintf("%q (only via --json)", prop)
	case slices.Contains(p.t.o.Positional, name):
		return "<" + name + ">"
	case f.kind == kObject:
		var sub []string
		for _, g := range p.t.flags {
			if g.required && strings.HasPrefix(strings.Join(g.path, "."), name+".") && g.kind != kObject {
				sub = append(sub, g.syntax())
			}
		}
		if len(sub) > 0 {
			return strings.Join(sub, " ")
		}
		return "--" + name + ".<field>"
	}
	return f.syntax()
}

// suggest names the closest flags.
func (p *parser) suggest(name string) string {
	type cand struct {
		s string
		d int
	}
	var all []string
	for _, f := range p.t.flags {
		switch f.kind {
		case kObject:
			all = append(all, f.name+"-json")
		case kJSON:
			all = append(all, f.name+"-json")
		case kBool:
			all = append(all, f.name, "no-"+f.name)
		default:
			all = append(all, f.name)
		}
	}
	all = append(all, "json", "args-file", "help")
	var cs []cand
	limit := max(2, len(name)/3)
	for _, s := range all {
		d := lev(name, s)
		if d <= limit || strings.HasPrefix(s, name) || strings.HasPrefix(name, s) {
			cs = append(cs, cand{s, d})
		}
	}
	if len(cs) == 0 {
		return ""
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].d < cs[j].d })
	var names []string
	for i, c := range cs {
		if i == 3 {
			break
		}
		names = append(names, "--"+c.s)
	}
	return " (did you mean " + strings.Join(names, ", ") + "?)"
}

func lev(a, b string) int {
	x, y := []rune(a), []rune(b)
	prev := make([]int, len(y)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(x); i++ {
		cur := make([]int, len(y)+1)
		cur[0] = i
		for j := 1; j <= len(y); j++ {
			c := 1
			if x[i-1] == y[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(y)]
}

func nested(path []string, v any) map[string]any {
	m := map[string]any{path[len(path)-1]: v}
	for i := len(path) - 2; i >= 0; i-- {
		m = map[string]any{path[i]: m}
	}
	return m
}

func set(dst map[string]any, path []string, v any) { deepMerge(dst, nested(path, v)) }

// deepMerge writes src into dst: objects merge key by key, anything else
// in src replaces.
func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, sm)
				continue
			}
			c := map[string]any{}
			deepMerge(c, sm)
			dst[k] = c
			continue
		}
		dst[k] = v
	}
}
