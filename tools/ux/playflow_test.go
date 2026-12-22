package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func bashTools() []json.RawMessage {
	return []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`),
		json.RawMessage(`{"type":"function","function":{"name":"write"}}`)}
}

// assistantCall is the assistant's message that calls bash with command.
func assistantCall(command string) json.RawMessage {
	a, _ := json.Marshal(map[string]string{"command": command})
	b, _ := json.Marshal(map[string]any{"role": "assistant", "content": nil,
		"tool_calls": []any{map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "bash", "arguments": string(a)}}}})
	return b
}

func TestPlayChange(t *testing.T) {
	for _, c := range []struct{ in, file, line string }{
		{"add a line 'ship it on friday' to README.md", "README.md", "ship it on friday"},
		{`Update docs/notes.txt saying the build is green.`, "docs/notes.txt", "the build is green"},
		{"write down: call the printer people", playFallbackFile, "call the printer people"},
		{"Change index.html: a footer with the date", "index.html", "a footer with the date"},
	} {
		f, l, ok := playChange(c.in)
		if !ok || f != c.file || l != c.line {
			t.Errorf("%q: got %q %q %v, want %q %q", c.in, f, l, ok, c.file, c.line)
		}
	}
	for _, in := range []string{"what does this project do?", "can we summarize the work done on friday?", "[dun] step 1 answered by you", "make it so"} {
		if f, l, ok := playChange(in); ok {
			t.Errorf("%q: a change %q %q", in, f, l)
		}
	}
}

func TestShellWords_RoundTripsShq(t *testing.T) {
	for _, s := range []string{"plain", "it's", `a "quoted" one`, "two  spaces", "back\\slash"} {
		w := shellWords("x " + shq(s) + " y")
		if len(w) != 3 || w[1] != s {
			t.Errorf("%q: %q", s, w)
		}
	}
}

// The whole round: a request proposes, the result is acknowledged, the
// approval appends the line with bash, the append's result is reported;
// a rejection changes nothing.
func TestPlayReply_ProposeApproveAppend(t *testing.T) {
	req := chatRequest{Tools: bashTools(), Messages: []json.RawMessage{msg("user", "add a line 'ship it' to README.md")}}
	_, call, args := playCall(req)
	var a struct{ Command string }
	if call != "bash" || json.Unmarshal([]byte(args), &a) != nil || !strings.HasPrefix(a.Command, "dunctl propose ") {
		t.Fatalf("the request: %q %s", call, args)
	}
	req.Messages = append(req.Messages, assistantCall(a.Command), msg("tool", `{"id":"pa1","status":"pending","step":"1"}`+"\nAdded as step 1 of your plan: your proposal"))
	if r, c, _ := playCall(req); c != "" || !strings.Contains(r, "README.md") || !strings.Contains(r, "ship it") {
		t.Fatalf("after proposing: %q %q", r, c)
	}
	approved := append(append([]json.RawMessage{}, req.Messages...), msg("assistant", "I proposed it."),
		msg("user", `[dun] step 1 ("a line for README.md you asked for") approved by you`+"\nyou approved proposal pa1"))
	_, call, args = playCall(chatRequest{Tools: bashTools(), Messages: approved})
	if call != "bash" || json.Unmarshal([]byte(args), &a) != nil || a.Command != playAppendCmd("README.md", "ship it") {
		t.Fatalf("the approval: %q %s", call, args)
	}
	approved = append(approved, assistantCall(a.Command), msg("tool", "ship it"))
	if r, _, _ := playCall(chatRequest{Tools: bashTools(), Messages: approved}); !strings.HasPrefix(r, "Done: README.md now ends with") {
		t.Fatalf("after the append: %q", r)
	}
	rejected := append(append([]json.RawMessage{}, req.Messages...), msg("assistant", "I proposed it."),
		msg("user", `[dun] step 1 ("a line for README.md you asked for") rejected by you`))
	if r, c, _ := playCall(chatRequest{Tools: bashTools(), Messages: rejected}); c != "" || !strings.Contains(r, "left README.md as it is") {
		t.Fatalf("the rejection: %q %q", r, c)
	}
}

// Every message gets an answer: a question, a discussion's, a
// sub-agent's step, a notice.
func TestPlayReply_AnswersAnything(t *testing.T) {
	for _, ms := range [][]json.RawMessage{
		{msg("user", "what does this project do?")},
		{msg("user", "Discuss one item with the person: your parent's proposal"), msg("assistant", "I have read it."), msg("user", "is it safe?")},
		{msg("user", "Work step 2 of your parent's plan: check the links")},
		{msg("user", "[notification] something happened")},
	} {
		r, c, _ := playCall(chatRequest{Tools: bashTools(), Messages: ms})
		if c != "" || strings.TrimSpace(r) == "" {
			t.Errorf("%s: %q %q", ms[len(ms)-1], r, c)
		}
	}
}

// The sign-in link sets the proxy's own cookie; a request without it is
// refused; with it, the gateway gets the token as a bearer and none of the
// browser's cookies, and the browser none of the gateway's.
func TestPlayProxy_SignsInWithItsOwnCookie(t *testing.T) {
	var gotAuth, gotCookie string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		http.SetCookie(w, &http.Cookie{Name: "dun_acp_token", Value: "sandbox"})
		_, _ = w.Write([]byte("desk"))
	}))
	defer gw.Close()
	h, err := playProxy("", "tok", "ux_play_1")
	if err != nil {
		t.Fatal(err)
	}
	h.proxy.Transport = http.DefaultTransport
	h.proxy.Director = func(base func(*http.Request)) func(*http.Request) {
		return func(r *http.Request) {
			base(r)
			r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(gw.URL, "http://")
		}
	}(h.proxy.Director)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", signinPath+"?k=wrong", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a wrong nonce: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", signinPath+"?k="+h.nonce, nil))
	cs := rec.Result().Cookies()
	if len(cs) != 1 || cs[0].Name != "ux_play_1" || cs[0].Value != h.nonce {
		t.Fatalf("the sign-in's cookies: %v", cs)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(cs[0])
	r.AddCookie(&http.Cookie{Name: "dun_acp_token", Value: "the-real-one"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 200 || gotAuth != "Bearer tok" || gotCookie != "" || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("signed in: %d auth %q cookie %q set %q", rec.Code, gotAuth, gotCookie, rec.Header().Get("Set-Cookie"))
	}
}
