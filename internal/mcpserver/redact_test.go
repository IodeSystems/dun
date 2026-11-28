package mcpserver

import (
	"context"
	"strings"
	"testing"
)

// A start error that echoes the command line keeps none of its secrets.
func TestRedact_StartErrorArgs(t *testing.T) {
	s := Server{ID: "x", Command: "npx", Args: []string{
		"-y", "@acme/mcp",
		"--token", "plainvalue1",
		"--api-key=plainvalue2",
		"-e", "DB_PASS=plainvalue3",
		"-H", "X-Custom: plainvalue4",
		"--header", "Authorization: Bearer plainvalue5",
		"ghp_abcdefghijklmnop1234",
		"https://h/mcp?key=plainvalue6",
		"--mode", "fast",
	}}
	msg := "start x: exec npx " + strings.Join(s.Args, " ") + ": exit status 1"
	got := Redact(s, msg)
	for _, leak := range []string{"plainvalue1", "plainvalue2", "plainvalue3", "plainvalue4", "plainvalue5", "plainvalue6", "ghp_abcdefghijklmnop1234"} {
		if strings.Contains(got, leak) {
			t.Errorf("%s left in: %s", leak, got)
		}
	}
	for _, keep := range []string{"--token", "--api-key=", "DB_PASS=", "@acme/mcp", "--mode fast", "exit status 1"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q lost: %s", keep, got)
		}
	}
}

// The other fields' rules hold as before.
func TestRedact_Fields(t *testing.T) {
	s := Server{ID: "x", Headers: map[string]string{"Authorization": "Bearer tok-123456"}, Env: []string{"K=envsecret"}}
	got := Redact(s, "HTTP 401 from https://h/mcp?api_key=zzz: Bearer tok-123456 envsecret")
	if strings.Contains(got, "zzz") || strings.Contains(got, "tok-123456") || strings.Contains(got, "envsecret") {
		t.Errorf("redact: %s", got)
	}
}

// A header or env value with $NAME is sent expanded: the expanded value
// is redacted too, and so is a token an Authorization hook returned.
func TestRedact_ExpandedAndLive(t *testing.T) {
	t.Setenv("M1_TOK", "expanded-secret-123")
	t.Setenv("M1_ENV", "envsecret-456")
	s := Server{ID: "m1", Headers: map[string]string{"Authorization": "Bearer $M1_TOK"}, Env: []string{"K=$M1_ENV"}}
	got := Redact(s, "HTTP 403: you sent Bearer expanded-secret-123 and envsecret-456")
	if strings.Contains(got, "secret-123") || strings.Contains(got, "envsecret") {
		t.Errorf("expanded value shown: %s", got)
	}
	auth := RecordAuth("m1", func(context.Context) (string, error) { return "Bearer live-token-789", nil })
	if _, err := auth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := Redact(s, "echo live-token-789"); strings.Contains(got, "live-token") {
		t.Errorf("live token shown: %s", got)
	}
	if got := Redact(Server{ID: "other"}, "echo live-token-789"); !strings.Contains(got, "live-token") {
		t.Errorf("another server's token redacted: %s", got)
	}
}
