package main

import (
	"os"
	"path"
	"strings"

	"github.com/iodesystems/dun/internal/buildinfo"
)

// Which gateway: the one resolver serve, update and an update's check
// use (docs/relay.md "Checking an update"). Each hop before it guessed
// the gateway's home or unit (systemd-run drops DUN_ACP_HOME; serve
// ignored service.json); now each is resolved once, the same way, and
// handed on explicitly (--home, --unit, -E DUN_ACP_HOME).

// gateway is one gateway's identity.
type gateway struct {
	Home  string // DUN_ACP_HOME: its state, update.json, running.json
	Unit  string // its service: dun-acp, dun-beta-host, dun-app
	Scope string // scopeUser, scopeSystem, scopeLaunchd, or "" (none known)
	Exe   string // its binary
}

// Scopes of a gateway's service.
const (
	scopeUser    = "user"    // a systemd user unit (user@UID.service)
	scopeSystem  = "system"  // a systemd system unit
	scopeLaunchd = "launchd" // a launchd agent
)

// gwWorld is what resolveGateway reads: the environment and this
// process's cgroup ("" off Linux). A variable for tests.
type gwWorld struct {
	getenv func(string) string
	cgroup string
}

func thisWorld() gwWorld {
	b, _ := os.ReadFile("/proc/self/cgroup")
	return gwWorld{getenv: os.Getenv, cgroup: string(b)}
}

// resolveGateway is the gateway of home (the home resolved: --home, else
// DUN_ACP_HOME, else ~/.config/dun-acp). Its unit: unitFlag when given;
// else, when self (this process is the gateway, serve), the unit it runs
// in (its cgroup's unit, or launchd's XPC_SERVICE_NAME); else the home's
// service.json; else dun-acp. Its scope: from this process's cgroup (the
// gateway's, or its update unit's, which shares it) or launchd.
func resolveGateway(home, unitFlag string, self bool, w gwWorld) gateway {
	g := gateway{Home: home}
	if exe, err := buildinfo.SelfExe(); err == nil {
		g.Exe = exe
	}
	unit, scope := cgroupUnit(w.cgroup)
	if label := w.getenv("XPC_SERVICE_NAME"); label != "" && scope == "" {
		scope = scopeLaunchd
		unit = strings.TrimPrefix(label, "com.iodesystems.")
	}
	g.Scope = scope
	switch {
	case unitFlag != "":
		g.Unit = unitFlag
	case self && unit != "" && validUnit(unit):
		g.Unit = unit
	case serviceUnit(home) != "":
		g.Unit = serviceUnit(home)
	default:
		g.Unit = "dun-acp"
	}
	return g
}

// cgroupUnit is the service a /proc/self/cgroup names, and its scope:
// "0::/user.slice/user-1000.slice/user@1000.service/app.slice/dun-acp.service"
// is dun-acp, user; "0::/system.slice/dun-app.service" dun-app, system.
func cgroupUnit(cgroup string) (string, string) {
	for _, line := range strings.Split(cgroup, "\n") {
		_, p, ok := strings.Cut(line, "::")
		if !ok {
			continue
		}
		base := path.Base(strings.TrimSpace(p))
		if !strings.HasSuffix(base, ".service") {
			continue
		}
		unit := strings.TrimSuffix(base, ".service")
		if strings.Contains(p, "/user@") {
			return unit, scopeUser
		}
		return unit, scopeSystem
	}
	return "", ""
}
