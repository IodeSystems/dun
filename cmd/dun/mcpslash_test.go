package main

import (
	"reflect"
	"strings"
	"testing"
)

// /mcp add|remove|enable|disable read the same words, and pass the scope.
func TestRouteSlash_MCPEdits(t *testing.T) {
	var controls, servers, replies []string
	r := slashRoutes{control: func(a, b string) { controls = append(controls, a+" "+b) },
		server: func(a, b string) { servers = append(servers, a+" "+b) }, reply: func(m string) { replies = append(replies, m) }}
	routeSlash("/mcp add notes --project notes-mcp --stdio", r)
	routeSlash("/mcp add web https://x.example/mcp", r)
	routeSlash("/mcp remove notes --session", r)
	routeSlash("/mcp rm notes", r)
	routeSlash("/mcp enable notes --project", r)
	routeSlash("/mcp disable notes", r)
	routeSlash("/mcp add notes", r)
	routeSlash("/mcp add a --session=s2 cmd", r)
	want := []string{
		`mcp add --project {"id":"notes","command":"notes-mcp","args":["--stdio"]}`,
		`mcp add --global {"id":"web","url":"https://x.example/mcp"}`,
		"mcp remove notes --session",
		"mcp remove notes",
	}
	if !reflect.DeepEqual(controls, want) {
		t.Errorf("controls\n got %q\nwant %q", controls, want)
	}
	if !reflect.DeepEqual(servers, []string{"notes on --project", "notes off"}) {
		t.Errorf("servers %q", servers)
	}
	if len(replies) != 2 || !strings.Contains(replies[0], "usage: /mcp add") || !strings.Contains(replies[1], "--session here") {
		t.Errorf("replies %q", replies)
	}
}
