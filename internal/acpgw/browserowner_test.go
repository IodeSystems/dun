package acpgw

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// mcpOf is the browser MCP server a session's agent was offered.
func mcpOf(t *testing.T, d *desk, sid string) (endpoint, auth string) {
	t.Helper()
	d.request("session/prompt", prompt(sid, "mcp"))
	g, _ := d.until("the agent's mcpServers", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:mcp:") })
	endpoint, auth = httpServer(json.RawMessage(strings.TrimPrefix(chunkText(g), "agent_message_chunk:mcp:")))
	if endpoint == "" {
		t.Fatal("no browser MCP server offered")
	}
	return endpoint, auth
}

// noteFor waits for the desk's browser note for sid with reason.
func noteFor(t *testing.T, d *desk, sid, reason string) {
	t.Helper()
	d.until("a "+reason+" note for "+sid, func(g got) bool {
		var p struct{ SessionID, Reason string }
		_ = json.Unmarshal(g.Params, &p)
		return g.Method == noteBrowser && p.SessionID == sid && p.Reason == reason
	})
}

// Two sessions of the fake agent each get a window of their own; neither
// acts on the other's; the person gives one's window to the other,
// releases it, and an unowned window someone watches is used only if the
// person allows.
func TestBrowserOwnership(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	page, _ := testPages(t)
	d := dial(t, hs)
	d.init()
	sid1, sid2, sid3 := d.newSession(), d.newSession(), d.newSession()
	e1, a1 := mcpOf(t, d, sid1)
	e2, a2 := mcpOf(t, d, sid2)
	e3, a3 := mcpOf(t, d, sid3)
	b1 := mcpBinding{agent: "fake", sid: sid1}
	b2 := mcpBinding{agent: "fake", sid: sid2}
	ctx := context.Background()

	// Each session's first use makes its own window.
	if r, _ := callTool(e1, a1, "browser_navigate", map[string]any{"url": page.URL}); r.IsError {
		t.Fatalf("1 navigate: %s", r.text())
	}
	if r, _ := callTool(e2, a2, "browser_navigate", map[string]any{"url": page.URL + "/two"}); r.IsError {
		t.Fatalf("2 navigate: %s", r.text())
	}
	w1, w2 := s.browsers.sessionWindow("fake", sid1), s.browsers.sessionWindow("fake", sid2)
	if w1 == nil || w2 == nil || w1 == w2 {
		t.Fatalf("windows %v and %v: want one each", w1, w2)
	}
	if i := w1.info(); i.Agent != "fake" || i.SessionID != sid1 || i.Acts != 1 || i.Acting {
		t.Errorf("1's window: %+v", i)
	}

	// Neither acts on the other's window, not even to read it.
	for _, name := range []string{"browser_navigate", "browser_read"} {
		if _, err := w1.tool(ctx, b2, name, json.RawMessage(`{"url":"`+page.URL+`/two"}`)); err == nil || !strings.Contains(err.Error(), "belongs to another session") {
			t.Errorf("%s by 2 on 1's window: %v", name, err)
		}
	}
	if _, err := w2.tool(ctx, b1, "browser_click", json.RawMessage(`{"text":"Page two"}`)); err == nil || !strings.Contains(err.Error(), "belongs to another session") {
		t.Errorf("a click by 1 on 2's window: %v", err)
	}
	if u := w1.info().URL; u != page.URL+"/" {
		t.Errorf("1's window moved to %s", u)
	}

	// Given to a session that is not there: refused.
	if err := w1.personInput(ctx, viewerMsg{T: "assign", Agent: "fake", SessionID: "nope"}); err == nil {
		t.Error("given to no session")
	}

	// The person gives 1's window to 2: 2's own window is let go (the
	// person keeps it, unowned); 1 is told once, and does nothing then.
	if err := w1.personInput(ctx, viewerMsg{T: "assign", Agent: "fake", SessionID: sid2}); err != nil {
		t.Fatal(err)
	}
	noteFor(t, d, sid1, "lost")
	if i := w1.info(); i.SessionID != sid2 || i.Driver != "agent" {
		t.Errorf("given: %+v", i)
	}
	if i := w2.info(); i.Agent != "" || i.Driver != "person" || i.Gone != "" {
		t.Errorf("2's own window once 2 was given another: %+v", i)
	}
	r, _ := callTool(e1, a1, "browser_navigate", map[string]any{"url": page.URL + "/two"})
	if !r.IsError || !strings.Contains(r.text(), "gave the browser window you were using to another session") {
		t.Errorf("1 after losing its window: %+v", r)
	}
	if u := w1.info().URL; u != page.URL+"/" {
		t.Errorf("1's old window moved to %s", u)
	}
	r, _ = callTool(e2, a2, "browser_read", map[string]any{"max_chars": 200})
	if r.IsError || !strings.HasPrefix(r.text(), "The person gave you a browser window") || !strings.Contains(r.text(), "Cobrowse test") {
		t.Errorf("2 given 1's window: %+v", r)
	}
	// 1's next action gets a new window of its own (the unowned ones are
	// not watched, so none is offered).
	if r, _ = callTool(e1, a1, "browser_navigate", map[string]any{"url": page.URL}); r.IsError {
		t.Fatalf("1 again: %s", r.text())
	}
	w3 := s.browsers.sessionWindow("fake", sid1)
	if w3 == nil || w3 == w1 || w3 == w2 {
		t.Fatalf("1's new window: %v", w3)
	}

	// Released: unowned; 2 is told.
	if err := w1.personInput(ctx, viewerMsg{T: "assign"}); err != nil {
		t.Fatal(err)
	}
	noteFor(t, d, sid2, "lost")
	if i := w1.info(); i.Agent != "" || i.Driver != "person" {
		t.Errorf("released: %+v", i)
	}
	if r, _ = callTool(e2, a2, "browser_read", nil); !r.IsError || !strings.Contains(r.text(), "released") {
		t.Errorf("2 after the release: %+v", r)
	}

	// An unowned window someone watches: a session with no window asks
	// there first. Refused, it gets its own (and is not asked again);
	// allowed, the window is the session's.
	v := dialViewer(t, hs.URL, "/browser/windows/"+w1.ID+"/ws")
	v.until("the window's state", func(m viewerOut) bool { return m.T == "state" })
	ch := make(chan toolResult, 1)
	go func() {
		r, _ := callTool(e2, a2, "browser_navigate", map[string]any{"url": page.URL + "/two"})
		ch <- r
	}()
	if a := waitAsk(t, w1, "claim", "refuse"); a.Kind != "claim" {
		t.Errorf("asked %+v", a)
	}
	if r = <-ch; r.IsError {
		t.Fatalf("2 refused the watched window: %s", r.text())
	}
	w4 := s.browsers.sessionWindow("fake", sid2)
	if w4 == nil || w4 == w1 || w4 == w2 || w4 == w3 {
		t.Fatalf("2's window after the person refused: %v", w4)
	}
	if u := w1.info().URL; u != page.URL+"/" {
		t.Errorf("the refused window moved to %s", u)
	}

	go func() { r, _ := callTool(e3, a3, "browser_read", map[string]any{"max_chars": 100}); ch <- r }()
	for i := 0; i < 200 && len(w1.info().Asks) == 0; i++ {
		v.until("a state", func(m viewerOut) bool { return m.T == "state" })
	}
	asks := w1.info().Asks
	if len(asks) != 1 || asks[0].Kind != "claim" || asks[0].Agent != "fake" || asks[0].SessionID != sid3 {
		t.Fatalf("the claim: %+v", asks)
	}
	w1.answer(asks[0].ID, "once")
	if r = <-ch; r.IsError || !strings.Contains(r.text(), "Cobrowse test") {
		t.Fatalf("3 allowed the watched window: %+v", r)
	}
	if i := w1.info(); i.SessionID != sid3 || i.Driver != "agent" {
		t.Errorf("claimed: %+v", i)
	}
	noteFor(t, d, sid3, "given")
}
