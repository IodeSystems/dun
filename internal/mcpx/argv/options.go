package argv

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Options are command-line forms beyond the MCP flag rules: the ones a
// static verb table (internal/ctl's dunctl verbs) needs to be served from
// a schema.Doc. The zero value is Parse's behavior.
type Options struct {
	// Cmd is the command words in usage lines (default the tool's name).
	Cmd string
	// Positional names top-level scalar properties that bare arguments
	// fill, in order. Each keeps its --flag. With any set, a bare argument
	// is positional, and everything after -- is too.
	Positional []string
	// Stdin names a top-level string property that stdin fills: read when
	// ParseWith gets a stdin and no "-" took it; blank stdin sets nothing;
	// otherwise it wins over the property's flag.
	Stdin string
	// StdinOnly: the Stdin property has no flag (--json still sets it).
	StdinOnly bool
	// Globals are flags, each taking a value, that are not the tool's
	// (--session): ParseWith returns them in Parsed.Globals.
	Globals []Global
	// DashNames: a flag name has - for the property name's _ (done_when is
	// --done-when); --done_when is taken too.
	DashNames bool
	// CommaStrings: an array of strings also takes a comma list (--needs
	// 1,2); otherwise string items are repeat-only.
	CommaStrings bool
}

// Global is a flag that is not the tool's.
type Global struct {
	Name string // without --
	Show string // how help writes the value: "<id>"
	Desc string
}

// Parsed is ParseWith's result.
type Parsed struct {
	Args    json.RawMessage
	Globals map[string]string // by Global.Name, the ones given
}

func (t *table) global(name string) bool {
	return slices.ContainsFunc(t.o.Globals, func(g Global) bool { return g.Name == name })
}

// checkOptions refuses Options that do not fit the tool: a caller's
// mistake, not the user's.
func (t *table) checkOptions() error {
	for _, n := range t.o.Positional {
		f := t.byPath[n]
		if f == nil || len(f.path) != 1 || f.kind > kEnum {
			return fmt.Errorf("argv: positional %q is not a top-level scalar property", n)
		}
	}
	if n := t.o.Stdin; n != "" {
		f := t.byPath[n]
		if f == nil || len(f.path) != 1 || f.kind != kString {
			return fmt.Errorf("argv: stdin %q is not a top-level string property", n)
		}
	}
	for _, g := range t.o.Globals {
		if _, clash := t.byName[g.Name]; clash || reserved(g.Name) {
			return fmt.Errorf("argv: global --%s is also the tool's flag", g.Name)
		}
	}
	return nil
}

// usageLine is "cmd <pos> [<opt>] --req <v> … [flags]".
func (t *table) usageLine(cmd string) string {
	parts := []string{clean(cmd, false)} // the tool name is the server's text
	for _, n := range t.o.Positional {
		if f := t.byPath[n]; f != nil && f.required {
			parts = append(parts, "<"+n+">")
		} else {
			parts = append(parts, "[<"+n+">]")
		}
	}
	for _, f := range t.flags {
		if f.required && f.kind != kObject && !slices.Contains(t.o.Positional, f.name) {
			parts = append(parts, f.syntax())
		}
	}
	if t.o.Stdin != "" {
		parts = append(parts, "[< "+t.o.Stdin+"]")
	}
	parts = append(parts, "[flags]")
	return strings.Join(parts, " ")
}

// positional sets the bare arguments' properties.
func (p *parser) positional() error {
	if len(p.pos) > len(p.t.o.Positional) {
		return p.fail("too many arguments: %q (quote a value that has spaces)", p.pos[len(p.t.o.Positional):])
	}
	for i, v := range p.pos {
		f := p.t.byPath[p.t.o.Positional[i]]
		x, err := p.scalar("<"+p.t.o.Positional[i]+">", f, v)
		if err != nil {
			return err
		}
		if err := p.setOnce(f.name, f, x); err != nil {
			return err
		}
	}
	return nil
}

// fromStdin fills Options.Stdin's property.
func (p *parser) fromStdin() error {
	if p.t.o.Stdin == "" || p.stdin == nil || p.stdinUsed {
		return nil
	}
	s, err := p.readStdin("stdin")
	if err != nil || strings.TrimSpace(s) == "" {
		return err
	}
	set(p.flags, []string{p.t.o.Stdin}, s)
	return nil
}
