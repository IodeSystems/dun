package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	ctlpkg "github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/argv"
	mcpxcli "github.com/iodesystems/dun/internal/mcpx/cli"
	"github.com/iodesystems/dun/internal/mcpx/gen/python"
	"github.com/iodesystems/dun/internal/mcpx/gen/ts"
	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/render"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// `dun mcp <verb>`: your MCP servers from a shell (docs/mcpx-protocol.md).
// `dun mcp` with no verb, or a group flag, is still dun as an MCP server
// on stdio (mcpserve.go): `claude mcp add dun -- dun mcp` keeps working.
//
// Which socket answers (docs "Client lookup"): $DUN_CTL, the session's
// own; else dund's mcp socket; else none: exit 4, except `call`, which
// starts the server itself for the one call (mcponeshot.go), with a
// warning. Inside a dun session's command with no $DUN_CTL, dund's socket
// is not used: a model's environment does not reach the person's socket.

// mcpCLIVerbs are dun mcp's verbs; anything else is the stdio server.
var mcpCLIVerbs = map[string]bool{"list": true, "status": true, "tools": true, "call": true, "gen": true,
	"add": true, "remove": true, "enable": true, "disable": true, "login": true, "logout": true}

// mcpCLI is what a dun mcp command reads and writes.
type mcpCLI struct {
	getenv         func(string) string
	cwd, home      string // home: DUN_HOME
	stdin          io.Reader
	stdout, stderr io.Writer
	stdinData      bool // stdin is a file or a pipe, not a terminal
}

func newMCPCLI(in io.Reader, out, errw io.Writer) *mcpCLI {
	cwd, _ := os.Getwd()
	return &mcpCLI{getenv: os.Getenv, cwd: cwd, home: harness.DunHome(), stdin: in, stdout: out, stderr: errw, stdinData: !stdinIsTTY()}
}

// mcpExit is an error with its exit code.
type mcpExit struct {
	code int
	err  error
}

func (e *mcpExit) Error() string { return e.err.Error() }
func (e *mcpExit) Unwrap() error { return e.err }

func exitWith(code int, err error) error { return &mcpExit{code, err} }

// mcpExitCode is err's exit code (render.ExitCode, mcpExit's own).
func mcpExitCode(err error) int {
	var e *mcpExit
	if errors.As(err, &e) {
		return e.code
	}
	return render.ExitCode(err)
}

func runMCPCLI(c *mcpCLI, args []string) int {
	root := c.root()
	root.SetArgs(args)
	root.SetOut(c.stdout)
	root.SetErr(c.stderr)
	err := root.Execute()
	if err == nil {
		return 0
	}
	code := mcpExitCode(err)
	if msg := err.Error(); msg != "" {
		fmt.Fprintln(c.stderr, "dun mcp:", msg)
	}
	if code == 0 {
		code = 1
	}
	return code
}

func (c *mcpCLI) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "dun mcp",
		Short: "your MCP servers from a shell; with no verb, dun as an MCP server on stdio",
		Long: "Your MCP servers from a shell: list them, call their tools, make Python or TS\n" +
			"modules of them, and add or switch them at a scope. With no verb, dun mcp is dun's\n" +
			"sessions as an MCP server on stdio (dun mcp serve --help).\n\n" +
			"A session's command reaches its session ($DUN_CTL); a shell reaches dund's mcp\n" +
			"socket. With neither, only call works: it starts the server for the one call.\n\n" +
			"Exit: 0 ok, 1 a tool error or a failed call, 2 usage, 3 the server needs\n" +
			"`dun mcp login <server>`, 4 no session or dund to ask.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	var asJSON bool
	list := &cobra.Command{Use: "list", Short: "every server: state, tools, auth", Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error { return c.list(cmd.Context(), "", asJSON, false) }}
	list.Flags().BoolVar(&asJSON, "json", false, "the mcp.servers result as JSON")
	status := &cobra.Command{Use: "status [server]", Short: "each server's state in full: why it failed, its login", Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, a []string) error {
			id := ""
			if len(a) == 1 {
				id = a[0]
			}
			return c.list(cmd.Context(), id, asJSON, true)
		}}
	status.Flags().BoolVar(&asJSON, "json", false, "the mcp.servers result as JSON")
	tools := &cobra.Command{Use: "tools <server>", Short: "a server's tools (it starts the server)", Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, a []string) error { return c.tools(cmd.Context(), a[0], asJSON) }}
	tools.Flags().BoolVar(&asJSON, "json", false, "the mcp.tools result as JSON")
	call := &cobra.Command{Use: "call <server> <tool> [--flags | --json '{…}'] [--output json] [--out-dir dir] [--timeout d]",
		Short:              "call a tool; its flags come from its schema (<tool> --help)",
		DisableFlagParsing: true,
		RunE:               func(cmd *cobra.Command, a []string) error { return c.call(cmd.Context(), a) }}
	var out string
	gen := &cobra.Command{Use: "gen python|ts <server> [--out dir]", Short: "a server's Python or TS module: its path in dun's cache, or written to --out",
		Args: usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, a []string) error { return c.gen(cmd.Context(), a[0], a[1], out) }}
	gen.Flags().StringVar(&out, "out", "", "write the module here (and only here) instead of naming the cache's")
	root.AddCommand(list, status, tools, call, gen)
	for _, verb := range []string{"add", "remove", "enable", "disable"} {
		use := verb + " <id> [--global|--project|--session[=<id>]]"
		short := map[string]string{"add": "add a server: <id> [flags] <url | command [args…]>", "remove": "remove a server at a scope",
			"enable": "turn a server on at a scope", "disable": "turn a server off at a scope"}[verb]
		if verb == "add" {
			use = mcpAddUsage
		}
		root.AddCommand(&cobra.Command{Use: use, Short: short, DisableFlagParsing: true,
			Long: short + "\n\nScopes: --global (every project; the default), --project (this directory's\n" +
				"project), --session (the session this command runs in; --session=<id> another\n" +
				"of yours). A session's edit goes to the session itself.\n\n" +
				"add's flags: --env K=V, --header 'K: V', --bearer <token or $NAME>, --timeout <s>,\n" +
				"--mode standalone|scripted, --instance shared|session|agent. $NAME is read when\n" +
				"the server starts, so the secret is in no file.",
			RunE: func(cmd *cobra.Command, a []string) error { return c.edit(cmd.Context(), verb, a) }})
	}
	for _, verb := range []string{"login", "logout"} {
		root.AddCommand(&cobra.Command{Use: verb + " <server>", Args: usageArgs(cobra.ExactArgs(1)),
			Short: map[string]string{"login": "log in to an OAuth server (in the browser)", "logout": "delete (and revoke) an OAuth server's token"}[verb],
			RunE:  func(cmd *cobra.Command, a []string) error { return c.login(cmd.Context(), verb, a[0]) }})
	}
	return root
}

// usageArgs is a cobra arg check whose error exits 2.
func usageArgs(f cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, a []string) error {
		if err := f(cmd, a); err != nil {
			return exitWith(protocol.ExitUsage, fmt.Errorf("%v — usage: dun mcp %s", err, cmd.Use))
		}
		return nil
	}
}

// --- the client ---

// mcpConn is the socket a command talks to.
type mcpConn struct {
	kind      string // "session" or "dund"
	sock      string
	token     string
	session   string
	workspace string // the dund socket's params.workspace
}

var errNoMCPSocket = errors.New("no session or dund to ask: run it in a dun session, or start dund (dun dund serve)")

// conn finds the socket (docs "Client lookup").
func (c *mcpCLI) conn() (*mcpConn, error) {
	if env := ctlpkg.FromEnv("", c.getenv); env.Sock != "" {
		return &mcpConn{kind: "session", sock: env.Sock, token: env.Token, session: env.Session}, nil
	}
	if c.getenv("DUN_SESSION_ID") != "" {
		return nil, exitWith(protocol.ExitNoSocket, errors.New("a dun session's command with no $DUN_CTL (a session's) does not use your dund's socket"))
	}
	if c.getenv("DUN_HOME") != "" {
		c.home = c.getenv("DUN_HOME")
	}
	sock := c.getenv("DUN_MCP_SOCK")
	if sock == "" {
		sock = dundcli.SocketFile(c.home, "mcp") // the first that is this user's socket
	}
	if st, err := os.Stat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
		return nil, exitWith(protocol.ExitNoSocket, errNoMCPSocket)
	}
	// The token goes only to this user's socket (another user could bind
	// the runtime-dir fallback first).
	if err := ctlpkg.CheckSocket(sock); err != nil {
		return nil, exitWith(protocol.ExitNoSocket, fmt.Errorf("dund's mcp socket: %w", err))
	}
	tok := c.getenv("DUN_MCP_TOKEN")
	if tok == "" {
		b, err := os.ReadFile(dund.MCPTokenFile(filepath.Join(c.home, "dund")))
		if err != nil {
			return nil, exitWith(protocol.ExitNoSocket, fmt.Errorf("dund's mcp token: %w", err))
		}
		tok = strings.TrimSpace(string(b))
	}
	return &mcpConn{kind: "dund", sock: sock, token: tok, workspace: c.cwd}, nil
}

// timeout is $DUN_CTL_TIMEOUT (a duration or seconds), else 0.
func (c *mcpCLI) timeout(flag string) (time.Duration, error) {
	v := flag
	if v == "" {
		v = c.getenv("DUN_CTL_TIMEOUT")
	}
	if v == "" {
		return 0, nil
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d, nil
	}
	var secs float64
	if _, err := fmt.Sscanf(v, "%g", &secs); err == nil && secs > 0 {
		return time.Duration(secs * float64(time.Second)), nil
	}
	return 0, exitWith(protocol.ExitUsage, fmt.Errorf("timeout %q: a duration (10m) or seconds", v))
}

// do sends one method and decodes its result into out. A reply's error is
// a *protocol.Error; a socket that does not answer exits 4.
func (k *mcpConn) do(ctx context.Context, method string, params, out any, timeout time.Duration) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req := ctlpkg.Request{ID: 1, Method: method, Token: k.token, Session: k.session, Params: p}
	if timeout > 0 {
		req.TimeoutMS = timeout.Milliseconds()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout+5*time.Second)
		defer cancel()
	}
	rep, err := ctlpkg.Call(ctx, k.sock, req)
	if err != nil {
		return exitWith(protocol.ExitNoSocket, fmt.Errorf("%s socket %s does not answer: %w", k.kind, k.sock, err))
	}
	if rep.V > protocol.Version {
		msg := fmt.Sprintf("the %s socket speaks mcpx v%d; this dun knows v%d", k.kind, rep.V, protocol.Version)
		if rep.Error != nil {
			msg += ": " + rep.Error.Message
		}
		return exitWith(protocol.ExitFailure, errors.New(msg))
	}
	if rep.Error != nil {
		return &protocol.Error{Message: rep.Error.Message, Code: rep.Error.Code, Data: rep.Error.Data}
	}
	if out != nil {
		return json.Unmarshal(rep.Result, out)
	}
	return nil
}

func (c *mcpCLI) json(v any) error {
	enc := json.NewEncoder(c.stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// --- list, status, tools ---

func (c *mcpCLI) list(ctx context.Context, id string, asJSON, full bool) error {
	k, err := c.conn()
	if err != nil {
		return err
	}
	var r protocol.ServersResult
	if err := k.do(ctx, protocol.MethodServers, protocol.ServersParams{Workspace: k.workspace}, &r, 0); err != nil {
		return err
	}
	if id != "" {
		var one []protocol.Server
		for _, s := range r.Servers {
			if s.ID == id {
				one = append(one, s)
			}
		}
		if len(one) == 0 {
			return exitWith(protocol.ExitUsage, fmt.Errorf("no server %q here", id))
		}
		r.Servers = one
	}
	if asJSON {
		return c.json(r)
	}
	if len(r.Servers) == 0 {
		fmt.Fprintln(c.stdout, "no servers — dun mcp add <id> <url | command>")
		return nil
	}
	if full {
		for _, s := range r.Servers {
			line := s.ID + ": " + s.State
			if s.State == protocol.StateRunning {
				line += fmt.Sprintf(" · %d tools", s.Tools)
			}
			line += " · auth " + s.Auth.State
			if s.Auth.Detail != "" {
				line += " (" + s.Auth.Detail + ")"
			}
			if s.Error != "" {
				line += "\n  " + s.Error
			}
			fmt.Fprintln(c.stdout, line)
		}
		return nil
	}
	// One line a server, as dunctl mcp and a session's prompt print it.
	fmt.Fprintln(c.stdout, "MCP servers (dun mcp tools <server> lists a server's tools; dun mcp status for state and auth):")
	for _, s := range r.Servers {
		fmt.Fprintln(c.stdout, mcpxcli.ServerLine(s))
	}
	return nil
}

// toolDocs is mcp.tools's result and its docs.
func toolDocs(ctx context.Context, k mcpCaller, server string) (protocol.ToolsResult, []*schema.Doc, error) {
	var r protocol.ToolsResult
	if err := k.call(ctx, protocol.MethodTools, protocol.ToolsParams{Server: server, Workspace: k.ws()}, &r); err != nil {
		return r, nil, err
	}
	docs, err := schema.FromTools(r)
	return r, docs, err
}

func (c *mcpCLI) tools(ctx context.Context, server string, asJSON bool) error {
	k, err := c.conn()
	if err != nil {
		return err
	}
	r, docs, err := toolDocs(ctx, sockCaller{k, 0}, server)
	if err != nil {
		return err
	}
	if asJSON {
		return c.json(r)
	}
	vals := make([]schema.Doc, len(docs))
	for i, d := range docs {
		vals[i] = *d
	}
	fmt.Fprint(c.stdout, strings.Replace(argv.HelpServer(server, vals), server+" <tool>", "dun mcp call "+server+" <tool>", 1))
	if len(r.Off) > 0 {
		fmt.Fprintln(c.stdout, "off: "+strings.Join(r.Off, ", "))
	}
	return nil
}

// --- call ---

// mcpCaller is a socket, or the one-shot's in-process server.
type mcpCaller interface {
	call(ctx context.Context, method string, params, out any) error
	ws() string
}

type sockCaller struct {
	k       *mcpConn
	timeout time.Duration
}

func (s sockCaller) call(ctx context.Context, method string, params, out any) error {
	return s.k.do(ctx, method, params, out, s.timeout)
}
func (s sockCaller) ws() string { return s.k.workspace }

var callGlobals = []argv.Global{
	{Name: "output", Show: "text|json", Desc: "json: the result as JSON (text by default)"},
	{Name: "out-dir", Show: "<dir>", Desc: "write images, audio and long text here (default a temp dir)"},
	{Name: "timeout", Show: "<duration>", Desc: "how long to wait (default 2m; DUN_CTL_TIMEOUT)"},
}

// within reports whether dir is base or under it (lexically; base "" is
// never).
func within(dir, base string) bool {
	if base == "" {
		return false
	}
	rel, err := filepath.Rel(base, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (c *mcpCLI) call(ctx context.Context, a []string) error {
	usage := "usage: dun mcp call <server> <tool> [--flags | --json '{…}'] (dun mcp call <server> --help lists its tools)"
	if len(a) == 0 || a[0] == "--help" || a[0] == "-h" {
		fmt.Fprintln(c.stdout, usage)
		return nil
	}
	server := a[0]
	var k mcpCaller
	conn, err := c.conn()
	switch {
	case err == nil:
		k = sockCaller{conn, 0}
	case mcpExitCode(err) == protocol.ExitNoSocket && c.getenv("DUN_SESSION_ID") == "":
		one, oerr := newOneShot(ctx, c.cwd, server)
		if oerr != nil {
			return oerr
		}
		defer one.close()
		fmt.Fprintf(c.stderr, "dun mcp: no session or dund: started %s for one call\n", server)
		k = one
	default:
		return err
	}
	r, docs, err := toolDocs(ctx, k, server)
	if err != nil {
		return err
	}
	if len(a) < 2 || a[1] == "--help" || a[1] == "-h" {
		vals := make([]schema.Doc, len(docs))
		for i, d := range docs {
			vals[i] = *d
		}
		fmt.Fprint(c.stdout, strings.Replace(argv.HelpServer(server, vals), server+" <tool>", "dun mcp call "+server+" <tool>", 1))
		return nil
	}
	tool := a[1]
	var doc *schema.Doc
	for _, d := range docs {
		if d.Name == tool {
			doc = d
		}
	}
	if doc == nil {
		if contains(r.Off, tool) {
			return &protocol.Error{Code: protocol.CodeToolOff, Message: server + "." + tool + " is switched off"}
		}
		return exitWith(protocol.ExitUsage, fmt.Errorf("%s has no tool %q (dun mcp tools %s)", server, tool, server))
	}
	var stdin io.Reader
	if c.stdinData {
		stdin = c.stdin
	}
	opts := argv.Options{Cmd: "dun mcp call " + server + " " + tool, Globals: callGlobals}
	p, err := argv.ParseWith(*doc, a[2:], stdin, opts)
	if errors.Is(err, argv.ErrHelp) {
		fmt.Fprint(c.stdout, argv.HelpWith(*doc, opts))
		return nil
	}
	if err != nil {
		return exitWith(protocol.ExitUsage, err)
	}
	output := p.Globals["output"]
	if output != "" && output != "text" && output != "json" {
		return exitWith(protocol.ExitUsage, fmt.Errorf("--output %q: text or json", output))
	}
	timeout, err := c.timeout(p.Globals["timeout"])
	if err != nil {
		return err
	}
	if sc, ok := k.(sockCaller); ok {
		sc.timeout = timeout
		k = sc
	}
	outDir := p.Globals["out-dir"]
	params := protocol.CallParams{Server: server, Tool: tool, Args: p.Args, Hash: doc.Hash, Workspace: k.ws()}
	if outDir != "" {
		if outDir, err = filepath.Abs(outDir); err != nil {
			return err
		}
		// A socket's server writes only into the workspace (or its own
		// dir); elsewhere, the reply comes inline and render writes it here.
		if _, sock := k.(sockCaller); !sock || within(outDir, k.ws()) {
			params.OutDir = outDir
		}
	}
	var res protocol.CallResult
	if err := k.call(ctx, protocol.MethodCall, params, &res); err != nil {
		return err
	}
	if res.Stale {
		fmt.Fprintf(c.stderr, "dun mcp: %s.%s changed since its schema was read; the call ran\n", server, tool)
	}
	if outDir == "" {
		d, err := ctlpkg.TmpDir("mcp") // <temp>/dun-<uid>/mcp, private
		if err != nil {
			return err
		}
		outDir = d
	}
	o, err := render.Render(res, render.Options{Tool: tool, OutDir: outDir, JSON: output == "json"})
	if err != nil {
		return err
	}
	fmt.Fprint(c.stdout, o.Stdout)
	fmt.Fprint(c.stderr, o.Stderr)
	if o.Code != 0 {
		return exitWith(o.Code, errors.New(""))
	}
	return nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// --- gen ---

func (c *mcpCLI) gen(ctx context.Context, lang, server, out string) error {
	if lang != protocol.LangPython && lang != protocol.LangTS {
		return exitWith(protocol.ExitUsage, fmt.Errorf("lang %q: python or ts", lang))
	}
	k, err := c.conn()
	if err != nil {
		return err
	}
	if out == "" {
		var b protocol.BindingsResult
		if err := k.do(ctx, protocol.MethodBindings, protocol.BindingsParams{Server: server, Lang: lang, Workspace: k.workspace}, &b, 0); err != nil {
			return err
		}
		fmt.Fprintln(c.stdout, b.Path)
		fmt.Fprintf(c.stderr, "dun mcp: %s module %s (import %s; --out <dir> writes a copy)\n", lang, b.Path, b.Import)
		return nil
	}
	_, docs, err := toolDocs(ctx, sockCaller{k, 0}, server)
	if err != nil {
		return err
	}
	var files []ts.File
	if lang == protocol.LangPython {
		files = []ts.File{{Name: python.ModuleName(server) + ".py", Content: python.Emit(server, docs, gencache.Generator)}}
	} else {
		files = ts.Emit(server, docs, gencache.Generator)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	for _, f := range files {
		p := filepath.Join(out, f.Name)
		if err := os.WriteFile(p, f.Content, 0o644); err != nil {
			return err
		}
		fmt.Fprintln(c.stdout, p)
	}
	runtime := "the dun_mcp package (on PYTHONPATH in a dun session)"
	if lang == protocol.LangTS {
		runtime = "@iodesystems/dun-mcp (DUN_MCP_JS in a dun session)"
	}
	fmt.Fprintf(c.stderr, "dun mcp: wrote %d file(s) to %s; it imports %s\n", len(files), out, runtime)
	return nil
}

// --- add, remove, enable, disable ---

func (c *mcpCLI) edit(ctx context.Context, verb string, a []string) error {
	if len(a) > 0 && (a[0] == "--help" || a[0] == "-h") {
		u := verb + " <id> [--global|--project|--session[=<id>]]"
		if verb == "add" {
			u = mcpAddUsage
		}
		fmt.Fprintln(c.stdout, "usage: dun mcp "+u)
		return nil
	}
	e, err := parseMCPEdit(verb, a)
	if err != nil {
		return exitWith(protocol.ExitUsage, err)
	}
	if e.Scope == "" {
		e.Scope = mcpserver.ScopeGlobal
	}
	if e.Scope == mcpserver.ScopeSession {
		return c.sessionEdit(ctx, e)
	}
	var msg string
	switch verb {
	case "add":
		spec, err := harness.PrepareAddSpec(ctx, e.Spec)
		if err != nil {
			return exitWith(protocol.ExitUsage, err)
		}
		path, err := mcpserver.PutServerAt(c.cwd, e.Scope, spec)
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("%s added at %s scope (%s); sessions start it at their next turn", e.ID, e.Scope, path)
		if spec.OAuth != nil {
			msg += "\nit logs in with OAuth: dun mcp login " + e.ID
		}
	case "remove":
		changed, err := mcpserver.RemoveAt(c.cwd, e.Scope, e.ID)
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("%s removed at %s scope (%s)", e.ID, e.Scope, strings.Join(changed, ", "))
	case "enable", "disable":
		if !c.knownServer(e.ID) {
			return &protocol.Error{Code: protocol.CodeUnknownServer, Message: fmt.Sprintf("no server %q here (dun mcp list)", e.ID)}
		}
		path, err := mcpserver.SetOnAt(c.cwd, e.Scope, e.ID, onOf(verb))
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("%s %s at %s scope (%s)", e.ID, map[string]string{"enable": "on", "disable": "off"}[verb], e.Scope, path)
	}
	fmt.Fprintln(c.stdout, msg)
	return nil
}

// knownServer reports whether id is a server here: dun's own or one the
// global or project layer of the directory names.
func (c *mcpCLI) knownServer(id string) bool {
	all, err := mcpserver.Resolve(c.cwd, c.cwd, "", mcpserver.DefaultServers(c.cwd, ""), nil, nil)
	if err != nil {
		return false
	}
	for _, s := range all {
		if s.ID == id {
			return true
		}
	}
	return false
}

// sessionEdit sends e to a session: the one this command runs in, or
// --session=<id>, with the session's person token
// (ctl.PersonTokenPath: $DUN_HOME/run/<id>.person), never
// DUN_SESSION_TOKEN.
//
// The session's half is mcp.scope (docs/mcpx-protocol.md), handled by
// harness.MCPScope (registered in internal/harness/mcpctl.go).
func (c *mcpCLI) sessionEdit(ctx context.Context, e mcpEdit) error {
	env := ctlpkg.FromEnv(e.Session, c.getenv)
	if env.Sock == "" {
		who := "this command is in no dun session"
		if e.Session != "" {
			who = "no socket for session " + e.Session + " (a session's)"
		}
		return exitWith(protocol.ExitNoSocket, errors.New(who+": --session edits go to the session; use --global or --project here"))
	}
	// The person's token, not the model's: mcp.scope takes no other.
	tok, err := ctlpkg.ReadPersonToken(env.Session, c.getenv("DUN_HOME"))
	if err != nil {
		return exitWith(protocol.ExitForCode(protocol.CodeNotAllowed), fmt.Errorf("session %s: no person token (%v): --session edits run from the person's shell on the host, not from the model's bash or a container", env.Session, err))
	}
	k := &mcpConn{kind: "session", sock: env.Sock, token: tok, session: env.Session}
	p := protocol.ScopeParams{Op: e.Verb, Server: e.ID}
	if e.Verb == "add" {
		p.Spec, _ = json.Marshal(e.Spec)
	}
	var r protocol.ScopeResult
	if err := k.do(ctx, protocol.MethodScope, p, &r, 2*time.Minute); err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) && pe.Code == protocol.CodeBadRequest && strings.Contains(pe.Message, "unknown method") {
			return fmt.Errorf("this session's dun does not take mcp.scope yet: %w", err)
		}
		return err
	}
	fmt.Fprintln(c.stdout, r.Message)
	return nil
}
