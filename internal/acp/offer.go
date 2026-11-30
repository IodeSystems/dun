package acp

import (
	"encoding/json"
	"strings"
	"time"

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

// editorFsStale: an editor_fs request older than this is from before the
// link dropped (a resubscribe replays it) and is not run: its engine has
// stopped waiting, and a replayed write would put old text in a buffer.
const editorFsStale = 30 * time.Second

// onEditorFs runs the engine's fs request on the editor and answers it
// (control "editor", "fs <json>").
func (s *session) onEditorFs(ev proto.Event, r *proto.EditorFs) {
	if r.Redacted || (!ev.TS.IsZero() && time.Since(ev.TS) > editorFsStale) {
		return // a replay: the log keeps no file text, and its engine stopped waiting
	}
	s.mu.Lock()
	o := s.offer
	s.mu.Unlock()
	reply := proto.EditorFsReply{ID: r.ID}
	switch {
	case o == nil:
		reply.Error = "no editor offer"
	case r.Op == "read" && o.ReadText:
		res, err := s.peer.ReadTextFile(s.ctx, sdk.ReadTextFileRequest{SessionId: sdk.SessionId(s.id), Path: r.Path})
		if err != nil {
			reply.Error = err.Error()
		}
		reply.Content = res.Content
	case r.Op == "write" && o.WriteText:
		if _, err := s.peer.WriteTextFile(s.ctx, sdk.WriteTextFileRequest{SessionId: sdk.SessionId(s.id), Path: r.Path, Content: r.Content}); err != nil {
			reply.Error = err.Error()
		}
	default:
		reply.Error = "the editor did not offer fs " + r.Op
	}
	if reply.Error != "" {
		s.log.Info("acp: editor fs", "session", s.id, "op", r.Op, "path", r.Path, "err", reply.Error)
	}
	b, err := json.Marshal(reply)
	if err != nil {
		return
	}
	if err := s.send("", &proto.ControlCmd{ID: "editor", Action: "fs " + string(b)}); err != nil {
		s.log.Debug("acp: editor fs reply", "session", s.id, "err", err)
	}
}
