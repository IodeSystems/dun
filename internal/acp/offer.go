package acp

import (
	"encoding/json"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// The editor's offer (proto.EditorOffer): its capabilities from initialize
// and a session's mcpServers, sent to the engine, which decides what dun
// does with each (/acp shows it). The bridge keeps no state of its own on
// it beyond resending it.

// clientOffer is the offer's part initialize gives: the client and its
// capabilities.
func clientOffer(info *sdk.Implementation, c sdk.ClientCapabilities) proto.EditorOffer {
	o := proto.EditorOffer{ReadText: c.Fs.ReadTextFile, WriteText: c.Fs.WriteTextFile, Terminal: c.Terminal}
	if info != nil {
		o.Client = strings.TrimSpace(info.Name + " " + info.Version)
	}
	if c.Elicitation != nil && c.Elicitation.Form != nil {
		o.Other = append(o.Other, "elicitation.form")
	}
	if c.Plan != nil {
		o.Other = append(o.Other, "plan")
	}
	if c.Auth.Terminal {
		o.Other = append(o.Other, "auth.terminal")
	}
	for _, a := range airCaps(c.Meta) {
		o.Other = append(o.Other, "air:"+a)
	}
	return o
}

// sessionOffer is base with a session's cwd and servers.
func sessionOffer(base proto.EditorOffer, cwd string, servers []sdk.McpServer) proto.EditorOffer {
	o := base
	o.Other = append([]string(nil), base.Other...)
	o.Cwd = cwd
	o.Servers = nil
	for _, m := range servers {
		if s, ok := editorServer(m); ok {
			o.Servers = append(o.Servers, s)
		}
	}
	return o
}

func editorServer(m sdk.McpServer) (proto.EditorServer, bool) {
	switch {
	case m.Stdio != nil:
		s := proto.EditorServer{Name: m.Stdio.Name, Transport: "stdio", Command: m.Stdio.Command, Args: m.Stdio.Args}
		for _, e := range m.Stdio.Env {
			s.Env = append(s.Env, proto.NamedVal{Name: e.Name, Value: e.Value})
		}
		return s, true
	case m.Http != nil:
		return proto.EditorServer{Name: m.Http.Name, Transport: "http", URL: m.Http.Url, Headers: headers(m.Http.Headers)}, true
	case m.Sse != nil:
		return proto.EditorServer{Name: m.Sse.Name, Transport: "sse", URL: m.Sse.Url, Headers: headers(m.Sse.Headers)}, true
	case m.Acp != nil:
		return proto.EditorServer{Name: m.Acp.Name, Transport: "acp"}, true
	}
	return proto.EditorServer{}, false
}

func headers(hs []sdk.HttpHeader) []proto.NamedVal {
	var out []proto.NamedVal
	for _, h := range hs {
		out = append(out, proto.NamedVal{Name: h.Name, Value: h.Value})
	}
	return out
}

// offerLog is the offer as a log line: names and transports, no values.
func offerLog(o proto.EditorOffer) []any {
	var srv []string
	for _, s := range o.Servers {
		srv = append(srv, s.Name+"("+s.Transport+")")
	}
	return []any{"client", o.Client, "read", o.ReadText, "write", o.WriteText, "terminal", o.Terminal,
		"other", strings.Join(o.Other, ","), "servers", strings.Join(srv, ",")}
}

// sendOffer sends the session's offer to its engine: at the session's
// open, and after each later snapshot or engine start (a new engine has
// none).
func (s *session) sendOffer() {
	s.mu.Lock()
	o := s.offer
	s.mu.Unlock()
	if o == nil {
		return
	}
	b, err := json.Marshal(o)
	if err != nil {
		return
	}
	if err := s.send("", &proto.ControlCmd{ID: "editor", Action: "offer " + string(b)}); err != nil {
		s.log.Debug("acp: editor offer", "session", s.id, "err", err)
	}
}
