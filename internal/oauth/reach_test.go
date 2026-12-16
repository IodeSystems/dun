package oauth

import "testing"

// A discovery fetch reaches loopback only from a loopback setup, and a
// private address only on the configured host: a LAN server's metadata
// cannot point dun at another port here or another host there.
func TestReach(t *testing.T) {
	for _, c := range []struct {
		configured, fetched string
		want                int
	}{
		{"https://mcp.example.com/mcp", "https://auth.example.com/", 0},
		{"https://mcp.example.com/mcp", "http://127.0.0.1:9/", 0},
		{"http://127.0.0.1:8080/mcp", "http://127.0.0.1:9000/", 1},
		{"http://localhost:9/", "http://[::1]:9/", 1},
		{"https://192.168.1.160/mcp", "https://192.168.1.160:8443/.well-known/x", 1},
		{"https://192.168.1.160/mcp", "https://192.168.1.161/", 0},
		{"https://192.168.1.160/mcp", "http://127.0.0.1:9/", 0},
		{"https://10.0.0.2/", "https://169.254.169.254/", 0},
		{"::not a url", "http://127.0.0.1/", 0},
	} {
		if got := len(reach(c.configured, c.fetched)); got != c.want {
			t.Errorf("reach(%q, %q): %d options, want %d", c.configured, c.fetched, got, c.want)
		}
	}
}
