package dundcli

import (
	"strings"
	"testing"
)

// A dund the gateway's `dun acp` starts is in a scope of its own (Carl
// 2026-12-18): in the gateway's service cgroup, the update's restart of
// that service (KillMode=control-group) stopped dund, cutting every turn.
// Outside a service (a terminal, a test's capped scope) it starts as
// before. The real systemd restart: TestGatewayRestartLeavesDund
// (cmd/dun, DUN_TEST_SYSTEMD=1).
func TestDundServeArgvScopesOutOfAService(t *testing.T) {
	oldIn, oldPre := inServiceCgroup, dundScopePrefix
	t.Cleanup(func() { inServiceCgroup, dundScopePrefix = oldIn, oldPre })
	pre := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--expand-environment=no", "--"}
	for _, tc := range []struct {
		name    string
		service bool
		pre     []string
		want    string
	}{
		{"in a service", true, pre, "systemd-run --user --scope --quiet --collect --expand-environment=no -- /b/dun dund serve --dun /b/dun"},
		{"in a service, no systemd-run", true, nil, "/b/dun dund serve --dun /b/dun"},
		{"a terminal", false, pre, "/b/dun dund serve --dun /b/dun"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inServiceCgroup = func() bool { return tc.service }
			dundScopePrefix = func() []string { return tc.pre }
			if got := strings.Join(dundServeArgv("/b/dun"), " "); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
			// The prefix is not grown by a second start.
			if got := strings.Join(dundServeArgv("/b/dun"), " "); got != tc.want {
				t.Fatalf("second: %s", got)
			}
		})
	}
}

func TestServiceCgroup(t *testing.T) {
	for text, want := range map[string]bool{
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/dun-acp-beta.service\n":              true,
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/tmux-spawn-dd21.scope\n":             false,
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/run-p1-i2.scope\n":                   false,
		"12:cpu:/\n1:name=systemd:/user.slice/user-1000.slice/user@1000.service/dun-acp.service\n0::/\n": true,
		"12:cpu:/system.slice/x.service\n1:name=systemd:/user.slice/session-2.scope\n":                   false,
		"0::/\n": false,
		"":       false,
	} {
		if got := serviceCgroup(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
