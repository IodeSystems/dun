package mcpserver

import (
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
