package hosttrust

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The scripts run here for real, under sh, against a fake root (DUN_ROOT,
// a temp dir) with every command that changes a machine replaced by a
// shim that records its arguments (useradd, setfacl, systemctl, …), and
// nothing run as root. Each test checks what was recorded and what was
// written under the root.

// shimmed are the commands the scripts may run that touch the machine:
// each is a shim here, never the real one.
var shimmed = []string{"useradd", "userdel", "setfacl", "systemctl", "systemd-run", "launchctl", "dscl", "chown",
	"install", "runuser", "sudo", "visudo", "trust", "id", "getent", "uname", "hostname"}

type rig struct {
	t    *testing.T
	root string
	bin  string
	log  string
	uid  string
	os   string
}

func newRig(t *testing.T, osName string) *rig {
	r := &rig{t: t, root: t.TempDir(), bin: t.TempDir(), uid: fmt.Sprint(os.Getuid()), os: osName}
	r.log = filepath.Join(t.TempDir(), "calls")
	for _, c := range shimmed {
		r.shim(c, "")
	}
	// id: the person is this test's uid; the separate user does not exist
	// until useradd made it; id -u alone is root (the setup's check).
	r.shim("id", `case "$*" in
  "-u") echo 0 ;;
  "-u carl") echo `+r.uid+` ;;
  "-u dun") [ -e "$LOGDIR/dun-made" ] && echo 990 || exit 1 ;;
  *) exit 1 ;;
esac`)
	r.shim("useradd", `touch "$LOGDIR/dun-made"; mkdir -p "$4"`)
	r.shim("uname", `echo `+osName)
	r.shim("hostname", `echo box`)
	r.shim("getent", `[ "$2" = carl ] && echo "carl:x:`+r.uid+`:`+r.uid+`::$DUN_ROOT_HOME:/bin/sh"`)
	r.shim("dscl", `case "$*" in *NFSHomeDirectory) [ "$3" = /Users/carl ] && echo "NFSHomeDirectory: $DUN_ROOT_HOME" ;; esac`)
	// install: copies (-d makes folders), owners ignored.
	r.shim("install", `d=0; args=""
while [ $# -gt 0 ]; do case $1 in -d) d=1; shift ;; -o|-g|-m) shift 2 ;; *) args="$args $1"; shift ;; esac; done
if [ $d = 1 ]; then for a in $args; do mkdir -p "$a"; done; else set -- $args; cp "$1" "$2"; fi`)
	return r
}

// shim writes bin/name: it records "name args" and runs body.
func (r *rig) shim(name, body string) {
	s := "#!/bin/sh\nprintf '%s\\n' \"" + name + " $*\" >> \"$LOGDIR/calls\"\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(r.bin, name), []byte(s), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) path(p string) string { return filepath.Join(r.root, p) }

func (r *rig) mkdir(p string) {
	if err := os.MkdirAll(r.path(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) write(p, s string) {
	r.mkdir(filepath.Dir(p))
	if err := os.WriteFile(r.path(p), []byte(s), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(p string) string {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

// run runs script (shipped, or a path) with args; it returns its output,
// and whether it succeeded.
func (r *rig) run(script string, args ...string) (string, bool) {
	r.t.Helper()
	p := script
	if !strings.Contains(script, "/") {
		dir := r.t.TempDir()
		if err := WriteScripts(dir); err != nil {
			r.t.Fatal(err)
		}
		p = filepath.Join(dir, script)
	}
	_ = os.Remove(filepath.Join(filepath.Dir(r.log), "calls"))
	cmd := exec.Command("sh", append([]string{p}, args...)...)
	cmd.Env = []string{"PATH=" + r.bin + ":/usr/bin:/bin", "DUN_ROOT=" + r.root, "LOGDIR=" + filepath.Dir(r.log), "DUN_ROOT_HOME=" + r.home(), "TMPDIR=" + r.t.TempDir()}
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func (r *rig) home() string {
	if r.os == "Darwin" {
		return "/Users/carl"
	}
	return "/home/carl"
}

// calls are the recorded commands, the root's path dropped so they read as
// on the machine.
func (r *rig) calls() []string {
	b, _ := os.ReadFile(r.log)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, strings.ReplaceAll(l, r.root, ""))
		}
	}
	return out
}

func has(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

func (r *rig) grantRig() {
	r.mkdir("/home/carl/src/dun")
	r.write("/etc/systemd/system/dun-acp.service.d/grants.conf", "[Service]\n")
}

func TestAFolderInTheHomeIsGranted(t *testing.T) {
	r := newRig(t, "Linux")
	r.grantRig()
	out, ok := r.run("folder-grant.sh", "dun", "carl", "/home/carl/src/dun", "dun-acp")
	if !ok {
		t.Fatal(out)
	}
	c := r.calls()
	for _, want := range []string{
		"setfacl -R -P -m u:dun:rwX /home/carl/src/dun",
		"setfacl -R -P -d -m u:dun:rwX /home/carl/src/dun",
		"setfacl -m u:dun:--x /home/carl",
		"setfacl -m u:dun:--x /home/carl/src",
		"systemctl daemon-reload",
	} {
		if !has(c, want) {
			t.Errorf("no %q in %q", want, c)
		}
	}
	if has(c, "setfacl -m u:dun:--x /home") {
		t.Error("a folder above the home that is not the person's was changed")
	}
	if g := r.read("/etc/systemd/system/dun-acp.service.d/grants.conf"); g != "[Service]\nBindPaths=/home/carl/src/dun\n" {
		t.Errorf("grants.conf %q", g)
	}
	// Twice: one line.
	if out, ok := r.run("folder-grant.sh", "dun", "carl", "/home/carl/src/dun", "dun-acp"); !ok {
		t.Fatal(out)
	}
	if g := r.read("/etc/systemd/system/dun-acp.service.d/grants.conf"); strings.Count(g, "BindPaths=") != 1 {
		t.Errorf("granted twice: %q", g)
	}
}

func TestFoldersOutsideWhatThePersonOwnsAreRefused(t *testing.T) {
	r := newRig(t, "Linux")
	r.grantRig()
	r.mkdir("/home/carl/.ssh")
	r.mkdir("/home/carl/.config/dun-acp")
	r.mkdir("/etc/x")
	r.mkdir("/srv/work")
	r.mkdir("/home/carl/real")
	if err := os.Symlink(r.path("/home/carl/real"), r.path("/home/carl/link")); err != nil {
		t.Fatal(err)
	}
	r.mkdir("/home/carl/real/inner")
	if err := os.Symlink(r.path("/etc"), r.path("/home/carl/etc")); err != nil {
		t.Fatal(err)
	}
	r.write("/home/carl/file", "x")
	for _, p := range []string{
		"/home/carl", "/home/carl/.ssh", "/home/carl/.config/dun-acp", "/etc/x", "/home/carl/link",
		"/home/carl/link/inner", "/home/carl/etc/x", "/home/carl/file", "/home/carl/missing",
		"/home/carl/src/../.ssh", "/home/carl/a b", "relative", "/home/carl/src/dun/",
	} {
		if out, ok := r.run("folder-grant.sh", "dun", "carl", p, "dun-acp"); ok {
			t.Errorf("%s granted: %s", p, out)
		}
		for _, c := range r.calls() {
			if strings.HasPrefix(c, "setfacl") || strings.HasPrefix(c, "systemctl") {
				t.Errorf("%s: %s ran", p, c)
			}
		}
	}
	// Outside the home, a folder the person owns is granted.
	if out, ok := r.run("folder-grant.sh", "dun", "carl", "/srv/work", "dun-acp"); !ok {
		t.Errorf("/srv/work: %s", out)
	}
	// One that is not the person's is not.
	r.shim("id", `[ "$*" = "-u carl" ] && echo 12345`)
	if out, ok := r.run("folder-grant.sh", "dun", "carl", "/home/carl/src/dun", "dun-acp"); ok || !strings.Contains(out, "is not carl's") {
		t.Errorf("not the person's: %v %s", ok, out)
	}
	// Root, as the user to grant, or the person.
	if _, ok := r.run("folder-grant.sh", "root", "carl", "/home/carl/src/dun", "dun-acp"); ok {
		t.Error("granted to root")
	}
}

func TestDeniedMatchesTheScript(t *testing.T) {
	s, _ := ByName("folder-grant.sh")
	for _, d := range Denied {
		if !regexp.MustCompile(`[ \t]` + regexp.QuoteMeta(d) + `[ \t\\;]`).MatchString(s.Text) {
			t.Errorf("%s is denied here but not in folder-grant.sh", d)
		}
	}
}

func TestARevokeTakesTheFolderBack(t *testing.T) {
	r := newRig(t, "Linux")
	r.grantRig()
	r.write("/etc/systemd/system/dun-acp.service.d/grants.conf", "[Service]\nBindPaths=/home/carl/src/dun\nBindPaths=/home/carl/other\n")
	if out, ok := r.run("folder-revoke.sh", "dun", "/home/carl/src/dun", "dun-acp"); !ok {
		t.Fatal(out)
	}
	c := r.calls()
	if !has(c, "setfacl -R -P -x u:dun /home/carl/src/dun") || !has(c, "setfacl -R -P -x d:u:dun /home/carl/src/dun") {
		t.Errorf("calls %q", c)
	}
	if g := r.read("/etc/systemd/system/dun-acp.service.d/grants.conf"); g != "[Service]\nBindPaths=/home/carl/other\n" {
		t.Errorf("grants.conf %q", g)
	}
	if _, ok := r.run("folder-revoke.sh", "dun", "/home/carl/never", "dun-acp"); ok {
		t.Error("revoked a folder never granted")
	}
}

// The unit's hardening, line for line.
func TestTheServiceIsHardened(t *testing.T) {
	r := newRig(t, "Linux")
	r.write("/var/lib/dun/.local/bin/dun-acp", "#!/bin/sh\n")
	_ = os.Chmod(r.path("/var/lib/dun/.local/bin/dun-acp"), 0o755)
	out, ok := r.run("service-install.sh", "dun", "/var/lib/dun", "/var/lib/dun/.config/dun-acp", "dun-acp", "1", "3600", "/var/lib/dun-acp-trust/queue", "--", "serve", "--relay", "https://app.example")
	if !ok {
		t.Fatal(out)
	}
	want := `[Unit]
Description=dun-acp as dun
After=network-online.target
Wants=network-online.target

[Service]
Environment=HOME=/var/lib/dun
Environment=DUN_ACP_HOME=/var/lib/dun/.config/dun-acp
WorkingDirectory=/var/lib/dun
ExecStart=/var/lib/dun/.local/bin/dun-acp serve --relay https://app.example
Restart=always
RestartSec=5
User=dun
Group=dun
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=tmpfs
ReadWritePaths=/var/lib/dun /var/lib/dun-acp-trust/queue
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
UMask=0077

[Install]
WantedBy=multi-user.target
`
	if got := r.read("/etc/systemd/system/dun-acp.service"); got != want {
		t.Errorf("dun-acp.service\n%s\nwant\n%s", got, want)
	}
	upd := r.read("/etc/systemd/system/dun-acp-update.service")
	for _, l := range []string{"User=dun", "NoNewPrivileges=yes", "ProtectSystem=strict", "ProtectHome=tmpfs", "PrivateTmp=yes", "ExecStart=/var/lib/dun/.local/bin/dun-acp update --restart none"} {
		if !strings.Contains(upd, l+"\n") {
			t.Errorf("the update service has no %s", l)
		}
	}
	if p := r.read("/etc/systemd/system/dun-acp-restart.path"); !strings.Contains(p, "PathChanged=/var/lib/dun/.local/bin/dun-acp\n") {
		t.Errorf("restart.path %q", p)
	}
	if g := r.read("/etc/systemd/system/dun-acp.service.d/grants.conf"); !strings.HasSuffix(g, "[Service]\n") {
		t.Errorf("grants.conf %q", g)
	}
	c := r.calls()
	for _, w := range []string{"systemctl daemon-reload", "systemctl enable dun-acp.service dun-acp-restart.path", "systemctl restart dun-acp.service", "systemctl enable --now dun-acp-update.timer"} {
		if !has(c, w) {
			t.Errorf("no %q in %q", w, c)
		}
	}
	// A word that is not plain is refused (it would be a second command).
	if _, ok := r.run("service-install.sh", "dun", "/var/lib/dun", "/var/lib/dun/.config/dun-acp", "dun-acp", "1", "3600", "/q", "--", "serve", "--x;rm"); ok {
		t.Error("a shell word reached ExecStart")
	}
}

func TestOnAMacTheServiceIsALaunchDaemonAsTheUser(t *testing.T) {
	r := newRig(t, "Darwin")
	r.write("/var/dun/.local/bin/dun-acp", "#!/bin/sh\n")
	_ = os.Chmod(r.path("/var/dun/.local/bin/dun-acp"), 0o755)
	if out, ok := r.run("service-install.sh", "dun", "/var/dun", "/var/dun/.config/dun-acp", "dun-acp", "0", "3600", "/var/db/dun-acp-trust/queue", "--", "serve", "--relay", "https://app.example"); !ok {
		t.Fatal(out)
	}
	p := r.read("/Library/LaunchDaemons/com.iodesystems.dun-acp.plist")
	for _, l := range []string{"<key>UserName</key><string>dun</string>", "<string>/var/dun/.local/bin/dun-acp</string>\n<string>serve</string>\n<string>--relay</string>\n<string>https://app.example</string>", "<key>DUN_ACP_HOME</key><string>/var/dun/.config/dun-acp</string>"} {
		if !strings.Contains(p, l) {
			t.Errorf("no %q in\n%s", l, p)
		}
	}
	if !has(r.calls(), "launchctl bootstrap system /Library/LaunchDaemons/com.iodesystems.dun-acp.plist") {
		t.Errorf("calls %q", r.calls())
	}
}

func TestOnAMacAFolderIsGrantedByACL(t *testing.T) {
	r := newRig(t, "Darwin")
	r.shim("chmod", "")
	r.shim("stat", `exec /usr/bin/stat -c %u "$3"`) // BSD stat's -f %u, on this Linux
	r.mkdir("/Users/carl/src/dun")
	if out, ok := r.run("folder-grant.sh", "dun", "carl", "/Users/carl/src/dun", "dun-acp"); !ok {
		t.Fatal(out)
	}
	if !has(r.calls(), "chmod -R +a dun allow list,add_file,search,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,file_inherit,directory_inherit /Users/carl/src/dun") {
		t.Errorf("calls %q", r.calls())
	}
}

func TestTheUserIsASystemUserWithNoShell(t *testing.T) {
	r := newRig(t, "Linux")
	if out, ok := r.run("user-create.sh", "dun", "/var/lib/dun"); !ok {
		t.Fatal(out)
	}
	if !has(r.calls(), "useradd --system --create-home --home-dir /var/lib/dun --shell /usr/sbin/nologin --user-group --comment dun-acp dun") {
		t.Errorf("calls %q", r.calls())
	}
	for _, bad := range [][]string{{"root;x", "/var/lib/dun"}, {"dun", "relative"}, {"dun", "/var/lib/../etc"}, {"Dun", "/x"}} {
		if _, ok := r.run("user-create.sh", bad...); ok {
			t.Errorf("%q made", bad)
		}
	}
	r.mkdir("/var/lib/dun")
	if _, ok := r.run("user-remove.sh", "dun", "dun-acp"); !ok {
		t.Error("remove")
	}
	if !has(r.calls(), "userdel dun") {
		t.Errorf("calls %q", r.calls())
	}
	r.write("/etc/systemd/system/dun-acp.service", "")
	if _, ok := r.run("user-remove.sh", "dun", "dun-acp"); ok {
		t.Error("the user was removed under its running service")
	}
}

func TestABuildInstallsOnlyWithTheApprovedSHA(t *testing.T) {
	r := newRig(t, "Linux")
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "dun-acp"), []byte("new build"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.mkdir("/var/lib/dun/dl")
	a := r.path("/var/lib/dun/dl/dun-acp.tar.gz")
	if out, err := exec.Command("tar", "-czf", a, "-C", src, "dun-acp").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	b, _ := os.ReadFile(a)
	h := sha256.Sum256(b)
	sha := hex.EncodeToString(h[:])
	if _, ok := r.run("build-install.sh", "dun", "/var/lib/dun", "v1.2.3", strings.Repeat("0", 64), "/var/lib/dun/dl/dun-acp.tar.gz"); ok {
		t.Fatal("installed with another sha")
	}
	if out, ok := r.run("build-install.sh", "dun", "/var/lib/dun", "v1.2.3", sha, "/var/lib/dun/dl/dun-acp.tar.gz"); !ok {
		t.Fatal(out)
	}
	if got := r.read("/var/lib/dun/.local/bin/dun-acp"); got != "new build" {
		t.Fatalf("installed %q", got)
	}
	if _, ok := r.run("build-install.sh", "dun", "/var/lib/dun", "v1.2.3", sha, "/tmp/elsewhere.tar.gz"); ok {
		t.Fatal("an archive outside the user's home")
	}
}

// The one elevation, whole: trust installed, the user, the build, the
// link, the host key (trust exec --init --json), the service, the queue's
// units (trust exec --drain, root's claimer), the sudoers line.
func TestTheSetupDoesTheOneElevationsSteps(t *testing.T) {
	r := newRig(t, "Linux")
	r.mkdir("/etc/sudoers.d")
	bin := t.TempDir()
	for _, n := range []string{"trust", "dun-acp"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scripts := t.TempDir()
	if err := WriteScripts(scripts); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("ab", 32)
	init := `{"host_key":"/etc/trust/host.key","host":"box","names":["box"],"link_key":"` + key + `","fingerprint":"f"}`
	r.shim("trust", `[ "$*" = "exec --init --json" ] && echo '`+init+`'`)
	r.shim("runuser", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/lib/dun/.config/dun-acp/trust.sock"}' ;; esac`)
	out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), "--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
		"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts, "--pair", "7-a-b-c", "--relay", "https://app.example", "--", "serve", "--relay", "https://app.example")
	if !ok {
		t.Fatal(out)
	}
	c := r.calls()
	as := "runuser -u dun -- env HOME=/var/lib/dun DUN_ACP_HOME=/var/lib/dun/.config/dun-acp /var/lib/dun/.local/bin/dun-acp "
	for _, w := range []string{
		"useradd --system --create-home --home-dir /var/lib/dun --shell /usr/sbin/nologin --user-group --comment dun-acp dun",
		as + "pair 7-a-b-c --relay https://app.example",
		as + "trust link --host box --queue /var/lib/dun-acp-trust/queue --person carl --unit dun-acp",
		"trust exec --init --json",
		as + "trust host-key " + init,
		"systemctl enable --now dun-acp-trust.path",
	} {
		if !has(c, w) {
			t.Errorf("no %q in\n%s", w, strings.Join(c, "\n"))
		}
	}
	if got := r.read("/etc/trust/exec-link.json"); !strings.Contains(got, "trust.sock") {
		t.Errorf("exec-link.json %q", got)
	}
	if st, _ := os.Stat(r.path("/etc/trust/exec-link.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("exec-link.json mode %v", st.Mode())
	}
	if got, want := r.read("/etc/sudoers.d/trust-exec"), "# trust exec, for carl (dun-acp trust-setup.sh): it runs only what a grant the\n# person approved names, checked by the pinned key; the ID is all a caller gives.\ncarl ALL=(root) NOPASSWD: /usr/local/bin/trust exec *\n"; got != want {
		t.Errorf("sudoers\n%q\nwant\n%q", got, want)
	}
	if got := r.read("/etc/systemd/system/dun-acp-trust.path"); !strings.Contains(got, "DirectoryNotEmpty=/var/lib/dun-acp-trust/queue\n") {
		t.Errorf("trust.path %q", got)
	}
	if got := r.read("/etc/systemd/system/dun-acp-trust.service"); !strings.Contains(got, "ExecStart=/usr/local/bin/trust exec --drain /var/lib/dun-acp-trust/queue\n") {
		t.Errorf("trust.service %q", got)
	}
	if _, err := os.Stat(r.path("/usr/local/libexec/dun-acp-trust-drain")); err == nil {
		t.Error("a drain script installed: trust exec --drain is the drain")
	}
	if !strings.Contains(r.read("/etc/systemd/system/dun-acp.service"), "NoNewPrivileges=yes\n") {
		t.Error("the service is not hardened")
	}
	// The person is not root, and the user is not the person.
	for _, bad := range [][]string{{"--person", "root", "--user", "dun"}, {"--person", "carl", "--user", "carl"}} {
		if _, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), append(bad, "--trust", "x", "--dun-acp", "x", "--scripts", scripts)...); ok {
			t.Errorf("%q set up", bad)
		}
	}
}

// The in-place move (docs/dun-acp.md "Trust: the one elevation"): a host
// already paired and running as its person moves to the separate user
// with no new pairing — its DUN_ACP_HOME (the pairing's keys, the
// system log, the sessions) is moved to the user's home, chowned to it,
// and trust links again from where it landed, reusing the moved keys.
func TestTheMoveReusesTheSystemsKeysAndNeedsNoNewPairing(t *testing.T) {
	r := newRig(t, "Linux")
	r.mkdir("/etc/sudoers.d")
	bin := t.TempDir()
	for _, n := range []string{"trust", "dun-acp"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scripts := t.TempDir()
	if err := WriteScripts(scripts); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("ab", 32)
	init := `{"host_key":"/etc/trust/host.key","host":"box","names":["box"],"link_key":"` + key + `","fingerprint":"f"}`
	r.shim("trust", `[ "$*" = "exec --init --json" ] && echo '`+init+`'`)
	r.shim("runuser", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/lib/dun/.config/dun-acp/trust.sock"}' ;; esac`)
	// The host, paired, runs as its person: its gateway home holds the
	// system's keys and what the pairing and the sessions left there.
	r.write("/home/carl/.config/dun-acp/hosts.json", `{"box":{"name":"box"}}`)
	r.write("/home/carl/.config/dun-acp/agents.json", `{"dun":1}`)
	r.write("/home/carl/.config/dun-acp/trust-link.key", strings.Repeat("cd", 32)+"\n")
	r.write("/home/carl/.config/dun-acp/sessions/s1/log.jsonl", "{\"seq\":1}\n")

	args := []string{"--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
		"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts}
	out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), append(append([]string{}, args...),
		"--move-home", "/home/carl/.config/dun-acp", "--", "serve", "--relay", "https://app.example")...)
	if !ok {
		t.Fatal(out)
	}
	c := r.calls()
	// No new pairing: the host keeps its identity.
	for _, w := range c {
		if strings.Contains(w, " pair ") {
			t.Errorf("paired again: %s", w)
		}
	}
	// The home moved to the user's home — moved, not copied — and is the
	// user's: the moved home is chowned to it.
	if _, err := os.Stat(r.path("/home/carl/.config/dun-acp")); err == nil {
		t.Error("the person's DUN_ACP_HOME is still there: it was copied, not moved")
	}
	for _, f := range []string{"hosts.json", "agents.json", "trust-link.key", "sessions/s1/log.jsonl"} {
		if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/" + f)); err != nil {
			t.Errorf("%s did not move: %v", f, err)
		}
	}
	if got := r.read("/var/lib/dun/.config/dun-acp/trust-link.key"); got != strings.Repeat("cd", 32)+"\n" {
		t.Errorf("the link key did not move as it was: %q", got)
	}
	if !has(c, "chown -R dun:dun /var/lib/dun/.config/dun-acp") {
		t.Errorf("the moved home was not chowned to the user: %q", c)
	}
	// Trust links again from the moved home: the link reuses the keys
	// that moved (runuser's DUN_ACP_HOME is the new gateway).
	as := "runuser -u dun -- env HOME=/var/lib/dun DUN_ACP_HOME=/var/lib/dun/.config/dun-acp /var/lib/dun/.local/bin/dun-acp "
	if !has(c, as+"trust link --host box --queue /var/lib/dun-acp-trust/queue --person carl --unit dun-acp") {
		t.Errorf("no link from the moved home in\n%s", strings.Join(c, "\n"))
	}
	if got := r.read("/etc/trust/exec-link.json"); !strings.Contains(got, "trust.sock") {
		t.Errorf("exec-link.json %q", got)
	}
	// A move that pairs is refused before anything changes: the
	// elevation keeps its pairing, so --pair has no place beside it.
	if out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), append(append([]string{}, args...),
		"--move-home", "/home/carl/.config/dun-acp", "--pair", "7-a-b-c", "--relay", "https://app.example")...); ok || !strings.Contains(out, "pairs nothing") {
		t.Errorf("a move beside --pair was not refused: %v %s", ok, out)
	}
	// A move onto a user that already has a gateway home is refused before
	// anything changes: mv would nest the person's home inside it.
	r.write("/home/carl/.config/dun-acp/hosts.json", `{"again":1}`)
	if out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), append(append([]string{}, args...),
		"--move-home", "/home/carl/.config/dun-acp", "--", "serve")...); ok || !strings.Contains(out, "already exists") {
		t.Errorf("a move onto an existing gateway home was not refused: %v %s", ok, out)
	}
	if got := r.read("/home/carl/.config/dun-acp/hosts.json"); got != `{"again":1}` {
		t.Errorf("the refused move changed the person's home: %q", got)
	}
	if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/dun-acp")); err == nil {
		t.Error("the refused move nested the person's home in the user's")
	}
}

// The move stops and disables the person's own gateway units before the
// home moves: a unit left running serves a home that has moved, and two
// gateways would share one identity (the spec's "the move stops the
// person's user units / and disables them"). Best effort: a host installed
// with --no-service has none, and the move completes all the same.
func TestTheMoveStopsAndDisablesThePersonsUserUnits(t *testing.T) {
	// moveHost rigs a host already paired and running as its person — the
	// move elevation's inputs — with mv recorded alongside the real move,
	// so the calls' order shows what happened before the home moved.
	moveHost := func(t *testing.T, osName string) (*rig, string, string, string) {
		t.Helper()
		r := newRig(t, osName)
		bin := t.TempDir()
		for _, n := range []string{"trust", "dun-acp"} {
			if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		scripts := t.TempDir()
		if err := WriteScripts(scripts); err != nil {
			t.Fatal(err)
		}
		init := `{"host_key":"/etc/trust/host.key","host":"box","names":["box"],"link_key":"` + strings.Repeat("ab", 32) + `","fingerprint":"f"}`
		r.shim("trust", `[ "$*" = "exec --init --json" ] && echo '`+init+`'`)
		home := "/home/carl"
		if osName == "Darwin" {
			home = "/Users/carl"
			r.shim("sudo", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/dun/.config/dun-acp/trust.sock"}' ;; esac`)
		} else {
			r.shim("runuser", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/lib/dun/.config/dun-acp/trust.sock"}' ;; esac`)
		}
		r.shim("mv", `exec /bin/mv "$@"`)
		r.write(home+"/.config/dun-acp/hosts.json", `{"box":{"name":"box"}}`)
		r.write(home+"/.config/dun-acp/sessions/s1/log.jsonl", "{\"seq\":1}\n")
		return r, filepath.Join(scripts, "trust-setup.sh"), bin, scripts
	}

	t.Run("linux", func(t *testing.T) {
		r, script, bin, scripts := moveHost(t, "Linux")
		out, ok := r.run(script, "--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
			"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts,
			"--move-home", "/home/carl/.config/dun-acp", "--", "serve", "--relay", "https://app.example")
		if !ok {
			t.Fatal(out)
		}
		c := r.calls()
		at := func(want string) int {
			for i, call := range c {
				if call == want {
					return i
				}
			}
			return -1
		}
		iStop := at("systemctl --user -M carl@ stop dun-acp.service dun-acp-update.service dun-acp-update.timer")
		iDis := at("systemctl --user -M carl@ disable dun-acp.service dun-acp-update.service dun-acp-update.timer")
		iMv := at("mv /home/carl/.config/dun-acp /var/lib/dun/.config/dun-acp")
		if iStop < 0 || iDis < 0 || iMv < 0 {
			t.Fatalf("the person's units were not stopped and disabled around the mv (stop=%d disable=%d mv=%d):\n%s", iStop, iDis, iMv, strings.Join(c, "\n"))
		}
		if iStop > iMv || iDis > iMv {
			t.Errorf("the home moved before the person's units stopped and disabled (stop=%d disable=%d mv=%d):\n%s", iStop, iDis, iMv, strings.Join(c, "\n"))
		}
		// The move completed: the sessions and their logs moved with it.
		if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/sessions/s1/log.jsonl")); err != nil {
			t.Errorf("the move did not complete: %v", err)
		}
	})

	t.Run("mac", func(t *testing.T) {
		r, script, bin, scripts := moveHost(t, "Darwin")
		out, ok := r.run(script, "--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
			"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts,
			"--move-home", "/Users/carl/.config/dun-acp", "--", "serve", "--relay", "https://app.example")
		if !ok {
			t.Fatal(out)
		}
		c := r.calls()
		at := func(want string) int {
			for i, call := range c {
				if call == want {
					return i
				}
			}
			return -1
		}
		g := "gui/" + r.uid
		iBoot := at("launchctl bootout " + g + "/com.iodesystems.dun-acp")
		iBootU := at("launchctl bootout " + g + "/com.iodesystems.dun-acp-update")
		iDis := at("launchctl disable " + g + "/com.iodesystems.dun-acp")
		iDisU := at("launchctl disable " + g + "/com.iodesystems.dun-acp-update")
		iMv := at("mv /Users/carl/.config/dun-acp /var/dun/.config/dun-acp")
		if iBoot < 0 || iBootU < 0 || iDis < 0 || iDisU < 0 || iMv < 0 {
			t.Fatalf("the person's agents were not booted out and disabled around the mv (boot=%d boot-update=%d disable=%d disable-update=%d mv=%d):\n%s", iBoot, iBootU, iDis, iDisU, iMv, strings.Join(c, "\n"))
		}
		if iBoot > iMv || iBootU > iMv || iDis > iMv || iDisU > iMv {
			t.Errorf("the home moved before the person's agents were booted out and disabled:\n%s", strings.Join(c, "\n"))
		}
		if _, err := os.Stat(r.path("/var/dun/.config/dun-acp/sessions/s1/log.jsonl")); err != nil {
			t.Errorf("the move did not complete: %v", err)
		}
	})

	t.Run("no units to stop", func(t *testing.T) {
		// A host installed with --no-service has none: the stop and the
		// disable fail, best effort, and the move completes all the same.
		r, script, bin, scripts := moveHost(t, "Linux")
		r.shim("systemctl", `case "$1 $2" in "--user -M") exit 1 ;; esac`)
		out, ok := r.run(script, "--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
			"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts,
			"--move-home", "/home/carl/.config/dun-acp", "--", "serve", "--relay", "https://app.example")
		if !ok {
			t.Fatalf("the move failed on a host with no units: %s", out)
		}
		c := r.calls()
		for _, w := range []string{
			"systemctl --user -M carl@ stop dun-acp.service dun-acp-update.service dun-acp-update.timer",
			"systemctl --user -M carl@ disable dun-acp.service dun-acp-update.service dun-acp-update.timer",
		} {
			if !has(c, w) {
				t.Errorf("no %q attempted in\n%s", w, strings.Join(c, "\n"))
			}
		}
		if _, err := os.Stat(r.path("/var/lib/dun/.config/dun-acp/sessions/s1/log.jsonl")); err != nil {
			t.Errorf("the move did not complete: %v", err)
		}
	})
}

// On a Mac the queue's claimer is a LaunchDaemon on QueueDirectories
// running trust exec --drain itself.
func TestOnAMacTheQueueIsDrainedByTrustExec(t *testing.T) {
	r := newRig(t, "Darwin")
	bin := t.TempDir()
	for _, n := range []string{"trust", "dun-acp"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scripts := t.TempDir()
	if err := WriteScripts(scripts); err != nil {
		t.Fatal(err)
	}
	r.shim("sudo", `case "$*" in *" trust link "*) echo '{"url":"unix:///var/dun/.config/dun-acp/trust.sock"}' ;; esac`)
	r.shim("trust", `[ "$*" = "exec --init --json" ] && echo '{"link_key":"`+strings.Repeat("ab", 32)+`"}'`)
	if out, ok := r.run(filepath.Join(scripts, "trust-setup.sh"), "--person", "carl", "--user", "dun", "--trust", filepath.Join(bin, "trust"),
		"--dun-acp", filepath.Join(bin, "dun-acp"), "--scripts", scripts, "--", "serve"); !ok {
		t.Fatal(out)
	}
	got := r.read("/Library/LaunchDaemons/com.iodesystems.dun-acp-trust.plist")
	for _, w := range []string{
		"<key>ProgramArguments</key><array><string>/usr/local/bin/trust</string><string>exec</string><string>--drain</string><string>/var/db/dun-acp-trust/queue</string></array>",
		"<key>QueueDirectories</key><array><string>/var/db/dun-acp-trust/queue</string></array>",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}
