package harness

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// An ACP editor's offer (proto.EditorOffer): what the editor said it can do
// and the MCP servers it handed dun at session/new or session/load. dun acp
// sends it; /acp shows it. The servers' env and header values stay in
// memory: no view, log line or file holds one.

type editorState struct {
	mu    sync.Mutex
	offer *proto.EditorOffer
	at    time.Time
	sess  editorPrefs // this session's mapping choices, for a session with no file (editormap.go)
}

// SetEditorOffer records what the editor offered. It returns a log line
// that names what was offered, no values.
func (h *Harness) SetEditorOffer(o proto.EditorOffer) string {
	h.editor.mu.Lock()
	h.editor.offer, h.editor.at = &o, time.Now()
	h.editor.mu.Unlock()
	return "editor offer: " + offerSummary(o)
}

// EditorOffer is the editor's offer; false when no ACP editor sent one.
func (h *Harness) EditorOffer() (proto.EditorOffer, bool) {
	h.editor.mu.Lock()
	defer h.editor.mu.Unlock()
	if h.editor.offer == nil {
		return proto.EditorOffer{}, false
	}
	return *h.editor.offer, true
}

// offerSummary is one line: the client, the capabilities, each server's
// name and transport.
func offerSummary(o proto.EditorOffer) string {
	var caps []string
	for _, c := range []struct {
		on   bool
		name string
	}{{o.ReadText, "fs.readTextFile"}, {o.WriteText, "fs.writeTextFile"}, {o.Terminal, "terminal"}} {
		if c.on {
			caps = append(caps, c.name)
		}
	}
	caps = append(caps, o.Other...)
	var srv []string
	for _, s := range o.Servers {
		srv = append(srv, s.Name+" ("+s.Transport+")")
	}
	return fmt.Sprintf("%s · cwd %s · capabilities: %s · MCP servers: %s", cmp.Or(o.Client, "an editor"), o.Cwd,
		cmp.Or(strings.Join(caps, ", "), "none"), cmp.Or(strings.Join(srv, ", "), "none"))
}

// editorServerWhat is a server as /acp shows it: its transport and what it
// runs or reaches, the env and header names only.
func editorServerWhat(s proto.EditorServer) string {
	var b strings.Builder
	b.WriteString(s.Transport)
	switch {
	case s.Command != "":
		b.WriteString(": " + strings.Join(append([]string{s.Command}, s.Args...), " "))
	case s.URL != "":
		b.WriteString(": " + s.URL)
	}
	if n := names(s.Env); n != "" {
		b.WriteString(" · env " + n)
	}
	if n := names(s.Headers); n != "" {
		b.WriteString(" · headers " + n)
	}
	return b.String()
}

func names(vs []proto.NamedVal) string {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, v.Name)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// EditorView is /acp: what the editor offered and what dun does with each
// offer.
func (h *Harness) EditorView() string {
	o, ok := h.EditorOffer()
	if !ok {
		return "acp: no editor offer — this session was not opened by an ACP editor (dun acp)"
	}
	h.editor.mu.Lock()
	at := h.editor.at
	h.editor.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "editor: %s · cwd %s · offered %s\n", cmp.Or(o.Client, "(no clientInfo)"), o.Cwd, at.Format("15:04:05"))
	b.WriteString("capabilities\n")
	for _, c := range []struct {
		name string
		on   bool
		use  string
	}{
		{"fs read", o.ReadText, "not used: dun's read reads the disk"},
		{"fs write", o.WriteText, "not used: dun's write writes the disk"},
		{"terminal", o.Terminal, "not used: dun runs commands itself (bash's background jobs, output caps, process-group kill)"},
	} {
		fmt.Fprintf(&b, "  %-9s %-11s %s\n", c.name, offered(c.on), c.use)
	}
	if len(o.Other) > 0 {
		fmt.Fprintf(&b, "  %-9s %s\n", "other", strings.Join(o.Other, ", "))
	}
	b.WriteString(h.editorServerLines(o))
	auto, from := true, "default"
	for _, sc := range editorScopes {
		if p := h.loadEditorPrefs(sc); p.Auto != nil {
			auto, from = *p.Auto, sc
			break
		}
	}
	fmt.Fprintf(&b, "\nnew editor servers connect: %s (%s) · /mcp map auto on|off [--session|--project|--global]", textOnOff(auto), from)
	return b.String()
}

func offered(on bool) string {
	if on {
		return "offered"
	}
	return "not offered"
}

func textOnOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
