package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s, err := Listen(filepath.Join(dir, "ctl.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	tok := NewToken()
	s.Allow(tok, Caller{Session: "s1", Role: RoleParent})
	s.Handle("echo", func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
		return Text{Text: c.Role + " " + string(p)}, nil
	})
	return s, tok
}

func TestSocketMode0600(t *testing.T) {
	s, _ := testServer(t)
	st, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestCall_Tokens(t *testing.T) {
	s, tok := testServer(t)
	ctx := context.Background()
	rep, err := Call(ctx, s.Path(), Request{ID: 7, Method: "echo", Token: tok, Params: json.RawMessage(`{"a":1}`)})
	if err != nil || rep.Error != nil || rep.ID != 7 || !strings.Contains(string(rep.Result), `parent {\"a\":1}`) {
		t.Fatalf("good call: %+v %v", rep, err)
	}
	for name, req := range map[string]Request{
		"no token":      {Method: "echo"},
		"wrong token":   {Method: "echo", Token: NewToken()},
		"other session": {Method: "echo", Token: tok, Session: "s2"},
		"unknown":       {Method: "nope", Token: tok},
	} {
		rep, err := Call(ctx, s.Path(), req)
		if err != nil || rep.Error == nil || rep.Result != nil {
			t.Errorf("%s: %+v %v", name, rep, err)
		}
	}
	s.Revoke(tok)
	if rep, _ := Call(ctx, s.Path(), Request{Method: "echo", Token: tok}); rep.Error == nil {
		t.Error("a revoked token still works")
	}
}

func TestListen_TooLongFallsBack(t *testing.T) {
	dir, _ := os.MkdirTemp("", "ctl")
	defer os.RemoveAll(dir)
	long := filepath.Join(dir, strings.Repeat("x", 120), "ctl.sock")
	s, err := Listen(long, filepath.Join(dir, "run", "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.HasSuffix(s.Path(), "run/s.sock") {
		t.Errorf("path %s", s.Path())
	}
	st, _ := os.Stat(filepath.Join(dir, "run"))
	if st.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", st.Mode())
	}
}

func TestParse(t *testing.T) {
	v, p, sess, help, err := Parse([]string{"plan", "add", "fix it", "--effort", "high", "--needs", "1, 2", "--done-when=tests pass", "--session", "x"})
	if err != nil || help != "" || v.Method != "plan.add" || sess != "x" {
		t.Fatalf("%v %q %v", v, help, err)
	}
	if p["title"] != "fix it" || p["effort"] != "high" || p["done_when"] != "tests pass" || strings.Join(p["needs"].([]string), ",") != "1,2" {
		t.Errorf("params %v", p)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"plan", "add", "x"}, "--done-when is required"},
		{[]string{"plan", "close", "3"}, "--account is required"},
		{[]string{"plan", "start"}, "missing N"},
		{[]string{"plan", "frob"}, `no verb "frob"`},
		{[]string{"plan", "start", "1", "2"}, "too many arguments"},
		{[]string{"agent", "run", "--bogus", "1"}, "unknown flag --bogus"},
	} {
		if _, _, _, _, err := Parse(c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.args, err)
		}
	}
	// --help on every verb and group, from the same table.
	for _, v := range Verbs {
		args := []string{v.Name, "--help"}
		if v.Group != "" {
			args = []string{v.Group, v.Name, "--help"}
		}
		_, _, _, help, err := Parse(args)
		if err != nil || !strings.HasPrefix(help, v.Usage()) {
			t.Errorf("%v: %q %v", args, help, err)
		}
	}
	for _, g := range Groups {
		if _, _, _, help, _ := Parse([]string{g, "--help"}); !strings.Contains(help, "dun "+g+" ") {
			t.Errorf("group %s: %q", g, help)
		}
	}
}

func TestRun_EndToEnd(t *testing.T) {
	s, tok := testServer(t)
	s.Handle("plan.show", func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
		return Text{Text: "shown " + string(p)}, nil
	})
	env := map[string]string{"DUN_CTL": s.Path(), "DUN_SESSION_TOKEN": tok, "DUN_SESSION": "s1"}
	var out, errb bytes.Buffer
	if code := Run([]string{"plan", "show", "2"}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if out.String() != "shown {\"id\":\"2\"}\n" {
		t.Errorf("out %q", out.String())
	}
	env["DUN_SESSION_TOKEN"] = "bad"
	out.Reset()
	if code := Run([]string{"plan", "show"}, func(k string) string { return env[k] }, nil, false, &out, &errb); code != 1 || !strings.Contains(errb.String(), "not allowed") {
		t.Errorf("bad token: %d %s", code, errb.String())
	}
}

func TestSockPaths(t *testing.T) {
	p := SockPaths("20260101-000000.sub3", "/h")
	if len(p) != 2 || !strings.HasSuffix(p[0], "dun-20260101-000000/ctl.sock") || p[1] != "/h/run/20260101-000000.sock" {
		t.Errorf("%v", p)
	}
}
