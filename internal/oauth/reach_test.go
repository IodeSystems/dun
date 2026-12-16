package oauth

import "testing"

// A login's discovery reaches this machine or its network only when the
// person configured it there; a public server gets agentkit's guard whole.
func TestReach(t *testing.T) {
	for in, want := range map[string]int{
		"https://mcp.example.com/mcp": 0,
		"http://127.0.0.1:8080/mcp":   1,
		"http://localhost:9/":         1,
		"http://[::1]:9/":             1,
		"https://192.168.1.160/mcp":   1,
		"https://10.0.0.2/":           1,
		"https://169.254.169.254/":    0,
		"::not a url":                 0,
	} {
		if got := len(reach(in)); got != want {
			t.Errorf("reach(%q): %d options, want %d", in, got, want)
		}
	}
}
