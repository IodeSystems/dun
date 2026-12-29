// Package cli is the mcpx command line (docs/mcpx-protocol.md): `dunctl
// mcp …` in a session's bash, and the front end any other mcpx command can
// share. Its parser is made at run time from the server's schemas
// (internal/mcpx/argv); results print through internal/mcpx/render; exit
// codes are protocol's.
//
//	dunctl mcp                          the servers, one line each
//	dunctl mcp <server> [--help]        its tools: name and first sentence
//	dunctl mcp <server> <tool> --help   the tool's flags
//	dunctl mcp <server> <tool> [flags]  call it
//
// --output json prints a reply's result as JSON; --timeout <duration>
// bounds the call; --out-dir <dir> is where files go.
//
// It imports nothing of dun's but internal/ctl's envelope and
// internal/mcpx.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/argv"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/render"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// IO is the command's world.
type IO struct {
	Getenv func(string) string
	// Stdin is read for "-" values and --json -; nil when it is a terminal.
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Run is `<prog> …`: args are the words after prog ("dunctl mcp"). It
// returns the exit code.
func Run(prog string, args []string, o IO) int {
	c := &cmd{prog: prog, io: o}
	return c.run(args)
}

type cmd struct {
	prog    string
	io      IO
	output  string // "" text, "json"
	timeout time.Duration
	outDir  string
}

func (c *cmd) errf(code int, format string, a ...any) int {
	fmt.Fprintf(c.io.Stderr, c.prog+": "+format+"\n", a...)
	return code
}

// globals are the flags every level takes, before the tool's.
var globals = []argv.Global{
	{Name: "output", Show: "text|json", Desc: "json: the reply's result as JSON (default text)"},
	{Name: "timeout", Show: "<duration>", Desc: "how long to wait (default per method; $DUN_CTL_TIMEOUT)"},
	{Name: "out-dir", Show: "<dir>", Desc: "where images and long text are written (default the session's)"},
}

func (c *cmd) setGlobal(name, v string) error {
	switch name {
	case "output":
		if v != "text" && v != "json" {
			return fmt.Errorf("--output %q: text or json", v)
		}
		c.output = v
	case "timeout":
		d, err := parseWait(v)
		if err != nil {
			return fmt.Errorf("--timeout %q: a duration (90s, 10m) or seconds", v)
		}
		c.timeout = d
	case "out-dir":
		abs, err := filepath.Abs(v)
		if err != nil {
			return err
		}
		c.outDir = abs
	}
	return nil
}

func parseWait(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d, nil
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
		return time.Duration(n * float64(time.Second)), nil
	}
	return 0, errors.New("not a duration")
}

func isHelp(a string) bool { return a == "--help" || a == "-h" || a == "help" }

// listing reads the server and listing levels' args: up to two words (a
// server, a tool) and the globals; rest is from the first word after the
// tool on (the tool's own flags, for argv).
func (c *cmd) listing(args []string) (words []string, help bool, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(words) == 2 {
			return words, help, args[i:], nil
		}
		if isHelp(a) {
			help = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, has := strings.Cut(a[2:], "=")
			if !slices.ContainsFunc(globals, func(g argv.Global) bool { return g.Name == name }) {
				if len(words) == 2 {
					return words, help, args[i:], nil
				}
				return nil, false, nil, fmt.Errorf("unknown flag --%s (a tool's flags go after the tool)", name)
			}
			if !has {
				if i+1 >= len(args) {
					return nil, false, nil, fmt.Errorf("--%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if err := c.setGlobal(name, val); err != nil {
				return nil, false, nil, err
			}
			continue
		}
		words = append(words, a)
	}
	return words, help, nil, nil
}

func (c *cmd) run(args []string) int {
	words, help, rest, err := c.listing(args)
	if err != nil {
		return c.errf(protocol.ExitUsage, "%v\n%s", err, c.usage())
	}
	if c.timeout == 0 {
		if d, err := parseWait(c.io.Getenv("DUN_CTL_TIMEOUT")); err == nil {
			c.timeout = d
		}
	}
	switch len(words) {
	case 0:
		if help && c.output == "" {
			fmt.Fprint(c.io.Stdout, c.usage())
			if _, ok := Lookup(c.io.Getenv); !ok {
				return 0
			}
		}
		return c.servers()
	case 1:
		return c.tools(words[0])
	}
	if help {
		rest = append(rest, "--help")
	}
	return c.call(words[0], words[1], rest)
}

func (c *cmd) usage() string {
	p := c.prog
	return p + "                          the MCP servers, one line each\n" +
		p + " <server> [--help]        a server's tools\n" +
		p + " <server> <tool> --help   a tool's flags\n" +
		p + " <server> <tool> [flags]  call it; --output json, --timeout <d>, --out-dir <dir>\n" +
		"Exit: 0 ok, 1 tool error or failure, 2 usage, 3 needs login, 4 no socket.\n"
}

// Socket is where a client calls, by the spec's lookup.
type Socket struct {
	Path, Token, Session string
	Session0             bool // the session socket (DUN_CTL)
}

// Lookup finds the socket (spec "Client lookup"): DUN_CTL (a session's,
// never falling through to dund), else dund's mcp socket; ok false: none.
func Lookup(getenv func(string) string) (Socket, bool) {
	if getenv("DUN_CTL") != "" || getenv("DUN_SESSION") != "" {
		e := ctl.FromEnv("", getenv)
		if e.Sock != "" {
			return Socket{Path: e.Sock, Token: e.Token, Session: e.Session, Session0: true}, true
		}
		if getenv("DUN_CTL") != "" {
			return Socket{}, false
		}
	}
	paths := []string{getenv("DUN_MCP_SOCK")}
	if paths[0] == "" {
		paths = DundSockets(getenv)
	}
	// Before the person's token goes to it: this user's socket, in a dir
	// no other user can bind in (ctl.CheckSocket).
	for _, p := range paths {
		if ctl.CheckSocket(p) == nil {
			return Socket{Path: p, Token: getenv("DUN_MCP_TOKEN")}, true
		}
	}
	return Socket{}, false
}

// DundSockets are where dund's mcp socket may be (ctl.HomeSocketPaths):
// $DUN_HOME/mcp.sock, or for a long $DUN_HOME one named by its hash in
// $XDG_RUNTIME_DIR, else <temp>/dun-<uid> (before v0.27 the shared temp
// dir: remove that after v0.27.x).
func DundSockets(getenv func(string) string) []string {
	home := getenv("DUN_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".dun")
		}
	}
	return ctl.HomeSocketPaths(home, "mcp")
}

// request is one call; a reply error comes back as *protocol.Error.
func (c *cmd) request(method string, params any, res any) error {
	sock, ok := Lookup(c.io.Getenv)
	if !ok {
		return render.ErrNoSocket
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var cancel context.CancelFunc
	req := ctl.Request{ID: 1, Method: method, Token: sock.Token, Session: sock.Session, Params: raw}
	if c.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.timeout+10*time.Second) // the server answers timeout first
		defer cancel()
		req.TimeoutMS = c.timeout.Milliseconds()
	}
	rep, err := ctl.Call(ctx, sock.Path, req)
	if err != nil {
		return fmt.Errorf("%w: %v", render.ErrNoSocket, err)
	}
	if rep.V > protocol.Version {
		msg := ""
		if rep.Error != nil {
			msg = ": " + rep.Error.Message
		}
		return fmt.Errorf("the socket speaks mcpx v%d; this %s knows v%d%s", rep.V, c.prog, protocol.Version, msg)
	}
	if rep.Error != nil {
		return &protocol.Error{Message: rep.Error.Message, Code: rep.Error.Code, Data: rep.Error.Data}
	}
	if res != nil {
		return json.Unmarshal(rep.Result, res)
	}
	return nil
}

// fail prints err and returns its exit code.
func (c *cmd) fail(err error) int {
	code := render.ExitCode(err)
	if errors.Is(err, render.ErrNoSocket) {
		fmt.Fprintf(c.io.Stderr, "%s: no socket: run it from a dun session's bash (DUN_CTL), or start dund (%v)\n", c.prog, err)
		return code
	}
	fmt.Fprintf(c.io.Stderr, "%s: %v\n", c.prog, err)
	return code
}

func (c *cmd) printJSON(v any) {
	enc := json.NewEncoder(c.io.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// BlurbMax is a server description's length at most, in characters.
const BlurbMax = 60

// Blurb is a server's description as mcp.servers sends it: one line, no
// final period, at most BlurbMax characters (cut at a word, with "…").
//
// A cut inside brackets closes them after the "…": "the editor's MCP server
// mcpshell (air-plugin:idea…" read as a line cut off mid-thought, and the
// model cannot tell where the description ended (i_1m99g3s3m9qw91121yv5f0,
// 2026-12-07). The room for the closers comes out of the text.
func Blurb(b string) string {
	b = strings.TrimSuffix(strings.Join(strings.Fields(b), " "), ".")
	r := []rune(b)
	if len(r) <= BlurbMax {
		return b
	}
	for limit := BlurbMax - 1; ; limit-- {
		cut := string(r[:limit])
		if i := strings.LastIndexByte(cut, ' '); i > BlurbMax/2 {
			cut = cut[:i]
		}
		cut = strings.TrimRight(cut, " ,;:([{")
		closers := openBrackets(cut)
		if len([]rune(cut))+1+len(closers) <= BlurbMax || limit <= 1 {
			return cut + "…" + closers
		}
	}
}

// openBrackets is what closes the brackets s leaves open, innermost first.
func openBrackets(s string) string {
	pair := map[rune]rune{'(': ')', '[': ']', '{': '}'}
	var open []rune
	for _, c := range s {
		switch c {
		case '(', '[', '{':
			open = append(open, pair[c])
		case ')', ']', '}':
			if n := len(open); n > 0 && open[n-1] == c {
				open = open[:n-1]
			}
		}
	}
	var b strings.Builder
	for i := len(open) - 1; i >= 0; i-- {
		b.WriteRune(open[i])
	}
	return b.String()
}

// ServerLine is a server's one line: "- <id> (<n> tools): <description>",
// the state in place of the count when it does not run. The same form as
// a session's prompt and its notices.
func ServerLine(s protocol.Server) string {
	var what string
	switch {
	case s.State == protocol.StateOff:
		what = "off"
	case s.Auth.State == protocol.AuthNeedsLogin || s.Auth.State == protocol.AuthLoginPending:
		what = "needs login"
	case s.State == protocol.StateRunning && s.Tools == 1:
		what = "1 tool"
	case s.State == protocol.StateRunning:
		what = fmt.Sprintf("%d tools", s.Tools)
	case s.State == protocol.StateStarting:
		what = "starting"
	case s.State == protocol.StateStopped:
		what = "starts on first use"
	default:
		what = "not available"
		if why := failReason(s); why != "" {
			what += ": " + why
		}
	}
	line := fmt.Sprintf("- %s (%s)", s.ID, what)
	if s.Description != "" {
		line += ": " + s.Description
	}
	return line
}

// failReason is a few stable words on why a server is not available, from
// its state and Error: "" when nothing is known. Short and stable on
// purpose: the line is in the prompt, and a session's notice is sent
// when a line changes, so a raw error (a port, a pid, a time) would make
// every retry news (i_1m99g3s3m9qw91121yv5f0, 2026-12-07: the model was
// told "gdrive (not available)" and nothing on why).
func failReason(s protocol.Server) string {
	if s.State == protocol.StateMissing {
		return "not installed"
	}
	e := strings.ToLower(s.Error)
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(e, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case e == "":
		return ""
	case has("deadline exceeded", "timed out", "timeout"):
		return "timed out"
	case has("401", "403", "unauthorized", "forbidden", "oauth", "login"):
		return "auth failed"
	case has("executable file not found", "no such file", "permission denied", "exec format", "fork/exec"):
		return "could not run its command"
	case has("not restarted"):
		return "kept exiting"
	case has("connection refused", "no such host", "network is unreachable"):
		return "unreachable"
	case has("eof", "exited", "exit status", "broken pipe"):
		return "exited"
	}
	return "start failed"
}

func (c *cmd) servers() int {
	var r protocol.ServersResult
	if err := c.request(protocol.MethodServers, protocol.ServersParams{Workspace: c.workspace()}, &r); err != nil {
		return c.fail(err)
	}
	if c.output == "json" {
		c.printJSON(r)
		return 0
	}
	if len(r.Servers) == 0 {
		fmt.Fprintln(c.io.Stdout, "No MCP servers.")
		return 0
	}
	fmt.Fprintf(c.io.Stdout, "MCP servers (%s <server> --help lists a server's tools):\n", c.prog)
	for _, s := range r.Servers {
		fmt.Fprintln(c.io.Stdout, ServerLine(s))
	}
	return 0
}

// workspace is the caller's dir for the dund socket; a session ignores it.
func (c *cmd) workspace() string {
	if sock, ok := Lookup(c.io.Getenv); ok && sock.Session0 {
		return ""
	}
	wd, _ := os.Getwd()
	return wd
}

// toolDocs is mcp.tools's result and its IR.
func (c *cmd) toolDocs(server string) (protocol.ToolsResult, []*schema.Doc, error) {
	var r protocol.ToolsResult
	if err := c.request(protocol.MethodTools, protocol.ToolsParams{Server: server, Workspace: c.workspace()}, &r); err != nil {
		return r, nil, err
	}
	docs, err := schema.FromTools(r)
	if err != nil {
		return r, nil, fmt.Errorf("the server's tools do not parse: %w", err)
	}
	return r, docs, nil
}

func (c *cmd) tools(server string) int {
	r, docs, err := c.toolDocs(server)
	if err != nil {
		return c.fail(err)
	}
	if c.output == "json" {
		c.printJSON(r)
		return 0
	}
	vals := make([]schema.Doc, len(docs))
	for i, d := range docs {
		vals[i] = *d
	}
	fmt.Fprint(c.io.Stdout, argv.HelpServer(c.prog+" "+server, vals))
	if len(r.Off) > 0 {
		fmt.Fprintf(c.io.Stdout, "switched off for this session: %s\n", strings.Join(r.Off, ", "))
	}
	return 0
}

func (c *cmd) call(server, tool string, rest []string) int {
	r, docs, err := c.toolDocs(server)
	if err != nil {
		return c.fail(err)
	}
	var doc *schema.Doc
	for _, d := range docs {
		if d.Name == tool {
			doc = d
		}
	}
	if doc == nil {
		if slices.Contains(r.Off, tool) {
			return c.errf(protocol.ExitFailure, "%s.%s is switched off for this session", server, tool)
		}
		names := make([]string, len(docs))
		for i, d := range docs {
			names[i] = d.Name
		}
		return c.errf(protocol.ExitUsage, "%s has no tool %q; its tools: %s", server, tool, strings.Join(names, ", "))
	}
	// The globals the tool's own flags leave free (a tool's --output wins).
	cmdWords := c.prog + " " + server + " " + tool
	var gs []argv.Global
	for _, g := range globals {
		if _, err := argv.ParseWith(*doc, nil, nil, argv.Options{Cmd: cmdWords, Globals: []argv.Global{g}}); err == nil || !strings.HasPrefix(err.Error(), "argv:") {
			gs = append(gs, g)
		}
	}
	opts := argv.Options{Cmd: cmdWords, Globals: gs}
	p, err := argv.ParseWith(*doc, rest, c.io.Stdin, opts)
	switch {
	case errors.Is(err, argv.ErrHelp):
		fmt.Fprint(c.io.Stdout, argv.HelpWith(*doc, opts))
		return 0
	case err != nil:
		return c.errf(protocol.ExitUsage, "%v", err)
	}
	for name, v := range p.Globals {
		if err := c.setGlobal(name, v); err != nil {
			return c.errf(protocol.ExitUsage, "%v", err)
		}
	}
	var res protocol.CallResult
	params := protocol.CallParams{Server: server, Tool: tool, Args: p.Args, Hash: doc.Hash, OutDir: c.outDir, Workspace: c.workspace()}
	if err := c.request(protocol.MethodCall, params, &res); err != nil {
		return c.fail(err)
	}
	if res.Stale {
		fmt.Fprintf(c.io.Stderr, "%s: %s.%s changed while this call was made\n", c.prog, server, tool)
	}
	spill := c.outDir
	if spill == "" {
		d, err := ctl.TmpDir("mcp") // <temp>/dun-<uid>/mcp, private
		if err != nil {
			return c.errf(protocol.ExitFailure, "%v", err)
		}
		spill = d
	}
	out, err := render.Render(res, render.Options{Tool: tool, OutDir: spill, JSON: c.output == "json"})
	if err != nil {
		return c.errf(protocol.ExitFailure, "%v", err)
	}
	fmt.Fprint(c.io.Stdout, out.Stdout)
	fmt.Fprint(c.io.Stderr, out.Stderr)
	return out.Code
}
