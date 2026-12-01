package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	mcpxserve "github.com/iodesystems/dun/internal/mcpx/serve"
	"github.com/iodesystems/dun/internal/oauth"
)

// `dun mcp call` with no session and no dund (docs/mcpx-protocol.md
// "Client lookup", step 3): the server runs in this process for the one
// call, from the global and project layers of the working directory, and
// stops after. The methods are internal/mcpx/serve's, as on the sockets.
// An OAuth server needs a stored login (dun mcp login): this never logs
// in.

type oneShot struct {
	srv *mcpxserve.Server
	mgr *mcpmgr.Manager
	s   mcpserver.Server
	dir string

	once sync.Once
	err  error

	logOut io.Writer // the log's writer before: agentkit's start lines are not this command's output
}

// newOneShot finds server for the directory cwd; it starts at the first
// method.
func newOneShot(_ context.Context, cwd, server string) (*oneShot, error) {
	all, err := mcpserver.ResolveProfile(cwd, cwd, "", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	var known []string
	for _, s := range all {
		if s.ID == server && !mcpserver.IsBuiltin(s.ID) {
			o := &oneShot{mgr: mcpmgr.NewManager(), s: s, dir: cwd, logOut: log.Writer()}
			log.SetOutput(io.Discard)
			// The person's own process: --out-dir may be any directory.
			o.srv = &mcpxserve.Server{B: o, OutRoots: func(string) []string { return []string{"/"} }}
			return o, nil
		}
		known = append(known, s.ID)
	}
	return nil, mcpxserve.Errorf(protocol.CodeUnknownServer, protocol.NotFoundData{Server: server, Known: known},
		"no server %q in the global or this directory's project layer", server)
}

func (o *oneShot) close() {
	o.mgr.Close()
	log.SetOutput(o.logOut)
}

func (o *oneShot) ws() string { return "" }

// call runs one method in this process.
func (o *oneShot) call(ctx context.Context, method string, params, out any) error {
	m, ok := o.srv.Methods()[method]
	if !ok {
		return fmt.Errorf("%s: not served for one call", method)
	}
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	d := m.Default
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	res, err := m.Fn(ctx, p)
	if err != nil {
		return err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// start connects the server, once.
func (o *oneShot) start(ctx context.Context) error {
	o.once.Do(func() { o.err = o.connect(ctx) })
	return o.err
}

func (o *oneShot) connect(ctx context.Context) error {
	s := o.s
	if !s.Autostart {
		return mcpxserve.Errorf(protocol.CodeToolOff, protocol.NotFoundData{Server: s.ID}, "%s is switched off (dun mcp enable %s)", s.ID, s.ID)
	}
	timeout := time.Duration(s.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	cfg := mcpmgr.MCPConfig{ID: s.ID, Name: s.ID, Args: s.Args, Env: s.Env, Timeout: int(timeout / time.Second), URL: s.URL, Headers: s.Headers}
	if s.URL == "" {
		cmd, err := mcpserver.EnsureCommand(ctx, s.Command, nil)
		if err != nil {
			return mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s: %s", s.ID, mcpserver.Redact(s, err.Error()))
		}
		cfg.Command = cmd
	}
	if s.URL != "" && s.OAuth != nil {
		o := *s.OAuth
		o.ClientSecret = oauth.ClientSecret(o)
		oc := oauth.NewClient(s.ID, s.URL, o, nil, nil)
		if st := oc.Status(); !st.LoggedIn || (!st.Fresh && !st.Refresh) {
			return mcpxserve.NeedsLogin(s.ID, st.String())
		}
		cfg.Authorization, cfg.OnUnauthorized = oc.Authorization, oc.OnUnauthorized
	}
	if s.URL != "" && s.TokenCmd != "" {
		out, err := exec.CommandContext(ctx, "sh", "-c", s.TokenCmd).Output()
		if err != nil {
			return mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s: token command: %s", s.ID, mcpserver.Redact(s, err.Error()))
		}
		tok := "Bearer " + strings.TrimSpace(string(out))
		cfg.Authorization = func(context.Context) (string, error) { return tok, nil }
	}
	cfg.Authorization = mcpserver.RecordAuth(s.ID, cfg.Authorization)
	if err := o.mgr.StartServer(ctx, cfg); err != nil {
		return mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s did not start: %s", s.ID, mcpserver.Redact(s, err.Error()))
	}
	deadline := time.Now().Add(timeout)
	for !o.mgr.ServerReady(s.ID) {
		if err := o.mgr.ServerReadyErr(s.ID); err != nil {
			return mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s: %s", s.ID, mcpserver.Redact(s, err.Error()))
		}
		if time.Now().After(deadline) {
			return mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s: no tools after %s", s.ID, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

func (o *oneShot) Servers(context.Context, string) ([]protocol.Server, error) {
	return nil, errors.New("not served for one call")
}

func (o *oneShot) Tools(ctx context.Context, _, server string) (mcpxserve.Listing, error) {
	if err := o.start(ctx); err != nil {
		return mcpxserve.Listing{}, err
	}
	l := mcpxserve.Listing{Off: map[string]bool{}}
	for _, t := range o.mgr.GetTools() {
		if t.ServerID != o.s.ID {
			continue
		}
		var in json.RawMessage
		if t.InputSchema != nil {
			in, _ = json.Marshal(t.InputSchema)
		}
		l.Tools = append(l.Tools, protocol.Tool{Name: t.Name, Description: t.Description, InputSchema: in, OutputSchema: t.OutputSchema, Annotations: t.Annotations})
		if on, _, _ := o.s.ToolState(t.Name); !on {
			l.Off[t.Name] = true
		}
	}
	return l, nil
}

func (o *oneShot) Call(ctx context.Context, _, _, tool string, args map[string]any) (mcpxserve.Raw, error) {
	if err := o.start(ctx); err != nil {
		return mcpxserve.Raw{}, err
	}
	res, err := o.mgr.CallToolRaw(ctx, o.s.ID, tool, args)
	if err != nil {
		return mcpxserve.Raw{}, mcpserver.RedactError(o.s, err)
	}
	out := mcpxserve.Raw{Structured: res.StructuredContent, IsError: res.IsError}
	for _, b := range res.Content {
		out.Content = append(out.Content, b.Raw)
	}
	return out, nil
}
