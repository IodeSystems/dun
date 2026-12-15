package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
)

// dun-acp service install: the gateway as a user service, and (with
// --update-timer) the timer that keeps it on the newest signed release. A
// systemd user unit on Linux, a launchd agent on a Mac; no root.
//
//	dun-acp service install [--unit dun-acp] [--update-timer [--update-every 1h]] [--no-start] -- serve ARGS...
//
// On Linux it writes, in ~/.config/systemd/user:
//
//	dun-acp.service         ExecStart=<this binary> serve ARGS…, Restart=on-failure
//	dun-acp-update.service  oneshot: <this binary> update --restart systemd --unit dun-acp
//	dun-acp-update.timer    runs it at boot and every --update-every
//
// then daemon-reload, enable --now, and loginctl enable-linger (so it runs
// with no one logged in). install.sh runs it once the binary is verified.

// service is what the unit files say.
type service struct {
	unit    string        // dun-acp
	exe     string        // this binary
	args    []string      // serve …
	home    string        // DUN_ACP_HOME, "" for the default
	updates bool          // the update timer
	every   time.Duration // its interval
}

func userUnitDir() string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home, _ := os.UserHomeDir()
		cfg = filepath.Join(home, ".config")
	}
	return filepath.Join(cfg, "systemd", "user")
}

// sdQuote quotes one ExecStart word for systemd: plain when it is safe,
// else in double quotes with \ and " escaped; % and $ are doubled (systemd
// expands specifiers and variables inside quotes too).
func sdQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	s = strings.ReplaceAll(s, "$", "$$")
	if s != "" && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_./:=,@+%$") == "" {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func sdLine(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = sdQuote(w)
	}
	return strings.Join(q, " ")
}

// systemdUnits are the files service install writes, by name.
func systemdUnits(s service) map[string]string {
	env := ""
	if s.home != "" {
		env = "Environment=" + sdQuote("DUN_ACP_HOME="+s.home) + "\n"
	}
	files := map[string]string{
		s.unit + ".service": "[Unit]\n" +
			"Description=dun-acp (" + strings.Join(s.args, " ") + ")\n" +
			"After=network-online.target\n" +
			"Wants=network-online.target\n\n" +
			"[Service]\n" + env +
			"ExecStart=" + sdLine(append([]string{s.exe}, s.args...)...) + "\n" +
			"Restart=on-failure\n" +
			"RestartSec=5\n\n" +
			"[Install]\n" +
			"WantedBy=default.target\n",
	}
	if s.updates {
		files[s.unit+"-update.service"] = "[Unit]\n" +
			"Description=Install the newest signed dun-acp release and restart " + s.unit + ".service\n" +
			"After=network-online.target\n" +
			"Wants=network-online.target\n\n" +
			"[Service]\n" +
			"Type=oneshot\n" + env +
			"ExecStart=" + sdLine(s.exe, "update", "--restart", "systemd", "--unit", s.unit) + "\n"
		files[s.unit+"-update.timer"] = "[Unit]\n" +
			"Description=Check for a new signed dun-acp release every " + s.every.String() + "\n\n" +
			"[Timer]\n" +
			"OnBootSec=5min\n" +
			fmt.Sprintf("OnUnitActiveSec=%ds\n", int(s.every.Seconds())) +
			"RandomizedDelaySec=5min\n" +
			"Persistent=true\n\n" +
			"[Install]\n" +
			"WantedBy=timers.target\n"
	}
	return files
}

// launchdPlists are the agents service install writes on a Mac, by name.
func launchdPlists(s service) map[string]string {
	plist := func(label string, words []string, extra string) string {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
		b.WriteString(`<plist version="1.0"><dict>` + "\n")
		b.WriteString("<key>Label</key><string>" + html.EscapeString(label) + "</string>\n")
		b.WriteString("<key>ProgramArguments</key><array>\n")
		for _, w := range words {
			b.WriteString("<string>" + html.EscapeString(w) + "</string>\n")
		}
		b.WriteString("</array>\n")
		if s.home != "" {
			b.WriteString("<key>EnvironmentVariables</key><dict><key>DUN_ACP_HOME</key><string>" + html.EscapeString(s.home) + "</string></dict>\n")
		}
		b.WriteString(extra)
		b.WriteString("</dict></plist>\n")
		return b.String()
	}
	label := agentLabel(s.unit)
	files := map[string]string{
		label + ".plist": plist(label, append([]string{s.exe}, s.args...), "<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>\n"),
	}
	if s.updates {
		files[label+"-update.plist"] = plist(label+"-update", []string{s.exe, "update", "--restart", "launchd", "--unit", s.unit},
			fmt.Sprintf("<key>StartInterval</key><integer>%d</integer><key>RunAtLoad</key><true/>\n", int(s.every.Seconds())))
	}
	return files
}

func serviceCmd(dir string, args []string) error {
	if len(args) == 0 || args[0] != "install" {
		return errors.New("usage: dun-acp service install [--unit dun-acp] [--update-timer [--update-every 1h]] [--no-start] -- serve ARGS...")
	}
	fs := flag.NewFlagSet("service install", flag.ExitOnError)
	unit := fs.String("unit", "dun-acp", "the service's name: dun-acp.service, or the launchd agent com.iodesystems.dun-acp")
	timer := fs.Bool("update-timer", false, "also install the timer that runs dun-acp update (the newest signed release, then a restart)")
	every := fs.Duration("update-every", defaultEvery, "how often the update timer checks")
	noStart := fs.Bool("no-start", false, "write the files; do not enable or start anything")
	_ = fs.Parse(args[1:])
	rest := fs.Args()
	if len(rest) == 0 || rest[0] != "serve" {
		return errors.New("service install: the service's command follows --: -- serve [--hostless …] or -- serve --relay URL")
	}
	if !validUnit(*unit) {
		return fmt.Errorf("--unit %q: letters, digits, '.', '_' and '-'", *unit)
	}
	if *every < time.Minute {
		return errors.New("--update-every: a minute or more")
	}
	exe, err := buildinfo.SelfExe()
	if err != nil {
		return err
	}
	s := service{unit: *unit, exe: exe, args: rest, home: os.Getenv("DUN_ACP_HOME"), updates: *timer, every: *every}
	if *timer && !updatable() {
		fmt.Fprintf(os.Stderr, "dun-acp: note: %s does not update itself; the timer will say so until a release is installed\n", versionLine())
	}
	if err := newRestarter().install(s, !*noStart); err != nil {
		return err
	}
	// The unit that runs this home's gateway, for dun-acp update run by
	// hand (the timer passes --unit): it restarts that one, not dun-acp.
	return writeServiceUnit(dir, *unit)
}

// serviceFile records, in a gateway's home, the unit service install made
// for it.
const serviceFile = "service.json"

func writeServiceUnit(dir, unit string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"unit": unit})
	return os.WriteFile(filepath.Join(dir, serviceFile), append(b, '\n'), 0o600)
}

// serviceUnit is the unit service install recorded in dir, "" for none.
func serviceUnit(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, serviceFile))
	if err != nil {
		return ""
	}
	var v struct {
		Unit string `json:"unit"`
	}
	if json.Unmarshal(b, &v) != nil || !validUnit(v.Unit) {
		return ""
	}
	return v.Unit
}

func validUnit(u string) bool {
	if u == "" || len(u) > 64 {
		return false
	}
	return strings.Trim(u, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-") == ""
}

// install writes s's files and, when start, enables and starts them.
func (r *restarter) install(s service, start bool) error {
	dir, files := r.unitDir, systemdUnits(s)
	if r.goos == "darwin" {
		dir, files = r.agentsDir, launchdPlists(s)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
		fmt.Println("wrote", p)
	}
	if !start {
		return nil
	}
	if r.goos == "darwin" {
		for name := range files {
			p := filepath.Join(dir, name)
			_ = r.run("launchctl", "unload", p)
			if err := r.run("launchctl", "load", "-w", p); err != nil {
				return err
			}
		}
		fmt.Printf("started: launchctl list %s\n", agentLabel(s.unit))
		return nil
	}
	if err := r.run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := r.run("systemctl", "--user", "enable", s.unit+".service"); err != nil {
		return err
	}
	// restart, not start: a reinstall (new arguments, a new binary) takes
	// effect on a unit that already runs.
	if err := r.run("systemctl", "--user", "restart", s.unit+".service"); err != nil {
		return err
	}
	if s.updates {
		if err := r.run("systemctl", "--user", "enable", "--now", s.unit+"-update.timer"); err != nil {
			return err
		}
	}
	if u, err := user.Current(); err == nil {
		if err := r.run("loginctl", "enable-linger", u.Username); err != nil {
			fmt.Fprintln(os.Stderr, "note: loginctl enable-linger failed; the service stops when you log out:", err)
		}
	}
	fmt.Printf("started: systemctl --user status %s.service", s.unit)
	if s.updates {
		fmt.Printf("; updates: systemctl --user list-timers %s-update.timer", s.unit)
	}
	fmt.Println()
	return nil
}
