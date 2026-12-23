package dundcli

import (
	"runtime"
	"testing"
)

// A dund that a service's process started (the gateway's `dun acp`, in a
// scope of its own) inherits INVOCATION_ID and is not a service: it
// re-execs into a new build. Taken for one, its upgrade became a handover
// no manager would restart (2026-12-23).
func TestServiceManaged(t *testing.T) {
	const scope = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/run-p2713605-i291973605.scope\n"
	const unit = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/dund.service\n"
	const gateway = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/dun-acp-beta.service\n"
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	linux := runtime.GOOS == "linux"
	for _, c := range []struct {
		name   string
		env    func(string) string
		cgroup string
		want   bool
	}{
		{"no manager", env(), unit, false},
		{"the unit's own process", env("INVOCATION_ID", "a", "SYSTEMD_EXEC_PID", "42"), unit, true},
		{"a gateway's child, exec pid not ours", env("INVOCATION_ID", "a", "SYSTEMD_EXEC_PID", "7"), scope, false},
		{"old systemd, in a scope", env("INVOCATION_ID", "a"), scope, !linux},
		{"old systemd, in dund's unit", env("INVOCATION_ID", "a"), unit, true},
		{"old systemd, in the gateway's unit", env("INVOCATION_ID", "a"), gateway, !linux},
		{"launchd, dund's label", env("XPC_SERVICE_NAME", "com.iodesystems.dund"), "", true},
		{"launchd, the gateway's label", env("XPC_SERVICE_NAME", "com.iodesystems.dun-acp-beta"), "", false},
	} {
		if got := serviceManaged(c.env, 42, c.cgroup); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if u := ServiceCgroupUnit(scope); u != "" {
		t.Errorf("a scope is %q", u)
	}
	if u := ServiceCgroupUnit("12:name=systemd:/user.slice/x/dund.service\n"); u != "dund.service" {
		t.Errorf("v1: %q", u)
	}
}
