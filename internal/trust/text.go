package trust

import (
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The files the helper writes, as text: tested line for line, since each
// is what decides who may do what.

var nameRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// ValidName reports whether n is a user name the helper writes into rules
// and units: lowercase POSIX, no shell or sudoers syntax.
func ValidName(n string) bool { return nameRE.MatchString(n) }

// HelperArgs are the only arguments the standing rule allows: the request
// comes on stdin.
var HelperArgs = []string{"run", "status"}

// Sudoers is /etc/sudoers.d/dun-acp-root: the person, the helper's path,
// its fixed arguments, nothing else.
func Sudoers(person string) string {
	cmds := make([]string, len(HelperArgs))
	for i, a := range HelperArgs {
		cmds[i] = HelperPath + " " + a
	}
	return "# dun-acp-root, written by dun-acp's trust setup (docs/dun-acp.md \"Trust: the one elevation\").\n" +
		"# Only " + person + " runs the helper, only with these arguments; the request is on stdin,\n" +
		"# and the helper checks its approval itself. Remove it: sudo " + HelperPath + " uninstall\n" +
		"Defaults!" + HelperPath + " env_reset, !requiretty\n" +
		person + " ALL=(root) NOPASSWD: " + strings.Join(cmds, ", ") + "\n"
}

// PolkitPolicy is the polkit action for running the helper with pkexec.
func PolkitPolicy() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE policyconfig PUBLIC "-//freedesktop//DTD PolicyKit Policy Configuration 1.0//EN" "http://www.freedesktop.org/standards/PolicyKit/1/policyconfig.dtd">
<policyconfig>
  <action id="` + PolkitAction + `">
    <description>Run dun-acp-root, dun-acp's helper</description>
    <message>dun-acp's helper changes the system</message>
    <defaults>
      <allow_any>no</allow_any>
      <allow_inactive>no</allow_inactive>
      <allow_active>auth_admin</allow_active>
    </defaults>
    <annotate key="org.freedesktop.policykit.exec.path">` + HelperPath + `</annotate>
  </action>
</policyconfig>
`
}

// PolkitRules lets the person, and no one else, run the helper with its
// fixed arguments without a password.
func PolkitRules(person string) string {
	var cmds []string
	for _, a := range HelperArgs {
		cmds = append(cmds, fmt.Sprintf("cmd == %q", HelperPath+" "+a))
	}
	return "// dun-acp-root, written by dun-acp's trust setup (docs/dun-acp.md \"Trust: the one elevation\").\n" +
		"// Only " + person + ", only these arguments; the helper checks each change's approval itself.\n" +
		"polkit.addRule(function(action, subject) {\n" +
		"  if (action.id != \"" + PolkitAction + "\") return polkit.Result.NOT_HANDLED;\n" +
		"  var cmd = action.lookup(\"command_line\");\n" +
		"  if (subject.user == \"" + person + "\" && (" + strings.Join(cmds, " || ") + ")) return polkit.Result.YES;\n" +
		"  return polkit.Result.NO;\n" +
		"});\n"
}

// sdQuote quotes one ExecStart word for systemd (as cmd/dun-acp's).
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

// Hardening is the separate user's service's sandbox: what the security
// overview lists. ProtectHome=tmpfs hides every home; the granted folders
// come back with BindPaths= (GrantsDropIn).
func Hardening(c *Config) []string {
	return []string{
		"User=" + c.User.Name,
		"Group=" + c.User.Name,
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ProtectHome=tmpfs",
		"ReadWritePaths=" + c.User.Home,
		"PrivateTmp=yes",
		"ProtectKernelTunables=yes",
		"ProtectKernelModules=yes",
		"ProtectControlGroups=yes",
		"RestrictSUIDSGID=yes",
		"LockPersonality=yes",
		"UMask=0077",
	}
}

// Exe is the separate user's dun-acp.
func Exe(c *Config) string { return filepath.Join(c.User.Home, ".local", "bin", "dun-acp") }

// Units are the systemd units of the separate user's service, by name:
// the gateway, its update timer (the update runs as the user, in its home,
// and restarts nothing), and a path unit that restarts the gateway when
// its binary changes (root's: the user cannot restart a system unit, and
// needs no helper to).
func Units(c *Config) map[string]string {
	env := "Environment=" + sdQuote("HOME="+c.User.Home) + "\n" +
		"Environment=" + sdQuote("DUN_ACP_HOME="+c.Gateway) + "\n" +
		"WorkingDirectory=" + c.User.Home + "\n"
	harden := strings.Join(Hardening(c), "\n") + "\n"
	u := c.Unit
	files := map[string]string{
		u + ".service": "[Unit]\n" +
			"Description=dun-acp as " + c.User.Name + " (" + strings.Join(c.Serve, " ") + ")\n" +
			"After=network-online.target\n" +
			"Wants=network-online.target\n\n" +
			"[Service]\n" + env +
			"ExecStart=" + sdLine(append([]string{Exe(c)}, c.Serve...)...) + "\n" +
			"Restart=always\n" +
			"RestartSec=5\n" + harden + "\n" +
			"[Install]\n" +
			"WantedBy=multi-user.target\n",
		u + "-restart.path": "[Unit]\n" +
			"Description=Restart " + u + ".service when its binary changes\n\n" +
			"[Path]\n" +
			"PathChanged=" + Exe(c) + "\n" +
			"Unit=" + u + "-restart.service\n\n" +
			"[Install]\n" +
			"WantedBy=multi-user.target\n",
		u + "-restart.service": "[Unit]\n" +
			"Description=Restart " + u + ".service onto its new binary\n\n" +
			"[Service]\n" +
			"Type=oneshot\n" +
			"ExecStart=systemctl try-restart " + u + ".service\n",
	}
	if c.Updates {
		files[u+"-update.service"] = "[Unit]\n" +
			"Description=Install the newest signed dun-acp release for " + c.User.Name + "\n" +
			"After=network-online.target\n" +
			"Wants=network-online.target\n\n" +
			"[Service]\n" +
			"Type=oneshot\n" + env +
			"ExecStart=" + sdLine(Exe(c), "update", "--restart", "none") + "\n" + harden
		files[u+"-update.timer"] = "[Unit]\n" +
			"Description=Check for a new signed dun-acp release every " + c.Every.String() + "\n\n" +
			"[Timer]\n" +
			"OnBootSec=5min\n" +
			fmt.Sprintf("OnUnitActiveSec=%ds\n", int(c.Every.Seconds())) +
			"RandomizedDelaySec=5min\n" +
			"Persistent=true\n\n" +
			"[Install]\n" +
			"WantedBy=timers.target\n"
	}
	return files
}

// GrantsDropIn is <unit>.service.d/grants.conf: each granted folder bound
// into the service's otherwise empty /home.
func GrantsDropIn(c *Config) string {
	g := append([]string(nil), c.Grants...)
	sort.Strings(g)
	var b strings.Builder
	b.WriteString("# Written by dun-acp-root: the folders granted to " + c.User.Name + " (docs/dun-acp.md \"Trust: the one elevation\").\n")
	b.WriteString("[Service]\n")
	for _, p := range g {
		b.WriteString("BindPaths=" + p + "\n")
	}
	return b.String()
}

// ForwarderService is the forwarder's unit: the person's process the dun
// gateway reaches the helper through (forward.go). Not NoNewPrivileges:
// it runs sudo (or pkexec), which needs it.
func ForwarderService(c *Config) string {
	return "[Unit]\n" +
		"Description=dun-acp's trust forwarder: " + c.User.Name + "'s gateway asks the helper through " + c.Person.Name + "\n\n" +
		"[Service]\n" +
		"User=" + c.Person.Name + "\n" +
		"Group=" + c.User.Name + "\n" +
		"RuntimeDirectory=" + filepath.Base(SocketDir) + "\n" +
		"RuntimeDirectoryMode=0750\n" +
		"UMask=0007\n" +
		"ExecStart=" + sdLine(HelperPath, "forward", "--method", c.Method, "--socket", SocketPath) + "\n" +
		"Restart=always\n" +
		"RestartSec=5\n" +
		"ProtectHome=read-only\n" +
		"PrivateTmp=yes\n\n" +
		"[Install]\n" +
		"WantedBy=multi-user.target\n"
}

// LaunchDaemons are the Mac's: the gateway as a launchd daemon with
// UserName (launchd has no sandbox like systemd's: on a Mac the separate
// user and the ACLs are the isolation), and the forwarder.
func LaunchDaemons(c *Config) map[string]string {
	plist := func(label, user string, words []string, env map[string]string, extra string) string {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
		b.WriteString(`<plist version="1.0"><dict>` + "\n")
		b.WriteString("<key>Label</key><string>" + html.EscapeString(label) + "</string>\n")
		b.WriteString("<key>UserName</key><string>" + html.EscapeString(user) + "</string>\n")
		b.WriteString("<key>ProgramArguments</key><array>\n")
		for _, w := range words {
			b.WriteString("<string>" + html.EscapeString(w) + "</string>\n")
		}
		b.WriteString("</array>\n")
		if len(env) > 0 {
			keys := make([]string, 0, len(env))
			for k := range env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteString("<key>EnvironmentVariables</key><dict>")
			for _, k := range keys {
				b.WriteString("<key>" + html.EscapeString(k) + "</key><string>" + html.EscapeString(env[k]) + "</string>")
			}
			b.WriteString("</dict>\n")
		}
		b.WriteString(extra)
		b.WriteString("</dict></plist>\n")
		return b.String()
	}
	label := "com.iodesystems." + c.Unit
	return map[string]string{
		label + ".plist": plist(label, c.User.Name, append([]string{Exe(c)}, c.Serve...),
			map[string]string{"HOME": c.User.Home, "DUN_ACP_HOME": c.Gateway}, "<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>\n"),
		"com.iodesystems." + ForwarderUnit + ".plist": plist("com.iodesystems."+ForwarderUnit, c.Person.Name,
			[]string{HelperPath, "forward", "--method", MethodSudo, "--socket", SocketPath}, nil, "<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>\n"),
	}
}
