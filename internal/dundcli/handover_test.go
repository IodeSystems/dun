//go:build unix

package dundcli

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeDun writes a script that says it is build ver and answers
// `serve --check` with checkExit (and the arguments it was given, to
// argsLog when set).
func fakeDun(t *testing.T, path, ver string, checkExit int, argsLog string) {
	t.Helper()
	log := ""
	if argsLog != "" {
		log = `echo "$*" > ` + argsLog + "\n"
	}
	script := "#!/bin/sh\n" +
		`case " $* " in *" --version "*) echo "dun ` + ver + `"; exit 0;; esac` + "\n" +
		log +
		`echo "dund: check said no" >&2` + "\n" +
		"exit " + strconv.Itoa(checkExit) + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leftovers are the files a handover left beside the service's binary,
// excluding <exe>.prev: the previous build kept for rollback (rollback.go)
// is expected to stay, and the upgrade-refused marker, while set, is too.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, ".") || n == "dun.prev" || n == "dun.upgrade-refused" {
			continue
		}
		out = append(out, n)
	}
	return out
}

var serviceArgs = []string{"dund", "--home", "/h", "serve", "--http", "127.0.0.1:1"}

// The new build is copied over the service's binary once it says the build
// it was asked for and passes `serve --check` with the service's own flags
// (as a handover from this pid); nothing else is left beside it.
func TestInstallHandoverReplacesTheServiceBinary(t *testing.T) {
	svcDir, newDir := t.TempDir(), t.TempDir()
	self, exe := filepath.Join(svcDir, "dun"), filepath.Join(newDir, "dun")
	argsLog := filepath.Join(t.TempDir(), "args")
	fakeDun(t, self, "v1", 0, "")
	fakeDun(t, exe, "v2", 0, argsLog)
	if err := canHandOver(self); err != nil {
		t.Fatal(err)
	}
	if err := installHandover(self, exe, "v2", serviceArgs); err != nil {
		t.Fatal(err)
	}
	if read(t, self) != read(t, exe) || ProbeVersion(self) != "v2" {
		t.Fatalf("the service's binary is not the new build: %q", ProbeVersion(self))
	}
	want := strings.Join(serviceArgs, " ") + " --check --handover-from " + strconv.Itoa(os.Getpid()) + "\n"
	if got := read(t, argsLog); got != want {
		t.Errorf("check args %q, want %q", got, want)
	}
	if l := leftovers(t, svcDir); len(l) != 0 {
		t.Errorf("left beside it: %v", l)
	}
}

// Nothing is replaced when the new build fails its check, is another build
// than asked, or is another kind of binary; the error says which.
func TestInstallHandoverRefusals(t *testing.T) {
	for _, c := range []struct {
		name, exeBase, ver string
		checkExit          int
		want               string
	}{
		{"check fails", "dun", "v2", 1, "fails `serve --check`"},
		{"other build", "dun", "v3", 0, "is build v3, not v2"},
		{"other kind", "dund", "v2", 0, "not the same kind of binary"},
	} {
		svcDir := t.TempDir()
		self, exe := filepath.Join(svcDir, "dun"), filepath.Join(t.TempDir(), c.exeBase)
		fakeDun(t, self, "v1", 0, "")
		fakeDun(t, exe, c.ver, c.checkExit, "")
		before := read(t, self)
		err := installHandover(self, exe, "v2", serviceArgs)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", c.name, err, c.want)
		}
		if read(t, self) != before {
			t.Errorf("%s: the service's binary was replaced", c.name)
		}
		if l := leftovers(t, svcDir); len(l) != 0 {
			t.Errorf("%s: left beside it: %v", c.name, l)
		}
	}
}

// The service's binary is the new build already (its file was replaced):
// checked, not copied.
func TestInstallHandoverOfItsOwnFile(t *testing.T) {
	self := filepath.Join(t.TempDir(), "dun")
	fakeDun(t, self, "v2", 0, "")
	if err := installHandover(self, self, "v2", serviceArgs); err != nil {
		t.Fatal(err)
	}
	fakeDun(t, self, "v2", 1, "")
	if err := installHandover(self, self, "v2", serviceArgs); err == nil {
		t.Fatal("a build that fails its check was taken")
	}
}

// A service whose binary sits where this user cannot write cannot upgrade
// itself, and says so.
func TestCanHandOverNeedsAWritableDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	self := filepath.Join(dir, "dun")
	fakeDun(t, self, "v1", 0, "")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if err := canHandOver(self); err == nil || !strings.Contains(err.Error(), "cannot write in "+dir) {
		t.Fatalf("canHandOver: %v", err)
	}
	if err := canHandOver(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing binary can hand over")
	}
}

// The check beside a live dund does not hold the live one's pidfile and
// HTTP port against the new build; the plain check still does.
func TestCheckBesideTheLiveDund(t *testing.T) {
	home := t.TempDir()
	l := &loader{home: home}
	live := os.Getppid() // a process that is alive and is not this one
	if err := os.WriteFile(l.pidfile(), []byte(strconv.Itoa(live)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	bin := filepath.Join(t.TempDir(), "dun")
	fakeDun(t, bin, "v2", 0, "")
	if err := check(l, bin, ln.Addr().String(), "", live); err != nil {
		t.Fatalf("handover check: %v", err)
	}
	if err := check(l, bin, ln.Addr().String(), "", 0); err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("plain check: %v", err)
	}
	if err := check(l, bin, "not an address", "", live); err == nil {
		t.Fatal("a bad HTTP address passed the handover check")
	}
	// The listener the live dund started from web.json (web.go), no flag.
	if err := saveWebState(home, webState{Enabled: true, Addr: ln.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	if err := check(l, bin, "", "", live); err != nil {
		t.Fatalf("handover check with web.json's live listener: %v", err)
	}
	_ = os.Remove(l.pidfile())
	if err := check(l, bin, "", "", 0); err == nil || !strings.Contains(err.Error(), "cannot bind") {
		t.Fatalf("plain check with web.json's busy address: %v", err)
	}

	// A registry the new build cannot load: New fails, check fails.
	regDir := filepath.Join(home, "dund")
	if err := os.MkdirAll(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "sessions.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	if err := check(l, bin, ln2.Addr().String(), "", live); err == nil {
		t.Fatal("handover check passed with a corrupt registry")
	}
}

// The plain check refuses a home a live dund owns before it reads the
// registry, and never writes the live registry or copies the rag indexes
// (Carl 2026-12-09: install beside a running dund resumed its sessions,
// then refused).
func TestCheckTouchesNoLiveState(t *testing.T) {
	home := t.TempDir()
	l := &loader{home: home}
	regDir := filepath.Join(home, "dund")
	if err := os.MkdirAll(filepath.Join(regDir, "rag", "set"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "sessions.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	live := os.Getppid()
	if err := os.WriteFile(l.pidfile(), []byte(strconv.Itoa(live)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "dun")
	fakeDun(t, bin, "v2", 0, "")
	// A corrupt registry would fail the load: "already runs" proves the
	// live dund is found first.
	if err := check(l, bin, "", "", 0); err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("plain check beside a live dund: %v", err)
	}

	// No live dund: the check loads a copy; the live file is unchanged.
	_ = os.Remove(l.pidfile())
	good := []byte(`{"sessions":[]}`)
	if err := os.WriteFile(filepath.Join(regDir, "sessions.json"), good, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(regDir)
	_ = check(l, bin, "", "", 0)
	after, _ := os.ReadDir(regDir)
	if len(after) != len(before) {
		t.Errorf("check changed the live registry dir: %d entries before, %d after", len(before), len(after))
	}
	if b, _ := os.ReadFile(filepath.Join(regDir, "sessions.json")); string(b) != string(good) {
		t.Errorf("check rewrote the live sessions.json: %q", b)
	}

	tmp, err := copyDirForCheck(regDir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	if _, err := os.Stat(filepath.Join(tmp, "rag")); err == nil {
		t.Error("the check's copy includes the rag indexes")
	}
}

// The check's copy of the registry stays readable by its owner whatever the
// source files' modes are: it was written with a DirEntry's Type().Perm()
// (always 0), so `service install`'s check could not open its own copy of
// mailboxes/*.json and schedule.json and refused to write the unit
// (incident 2026-12-11).
func TestCopyDirForCheckKeepsTheCopyReadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0000 file; the test needs an ordinary user")
	}
	regDir := filepath.Join(t.TempDir(), "dund")
	if err := os.MkdirAll(filepath.Join(regDir, "mailboxes"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]os.FileMode{
		"schedule.json":    0o600,
		"sessions.json":    0o400,
		"mailboxes/a.json": 0o600,
		"mailboxes/b.json": 0o400,
	}
	for rel, mode := range files {
		p := filepath.Join(regDir, rel)
		if err := os.WriteFile(p, []byte(`{"x":"`+rel+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	tmp, err := copyDirForCheck(regDir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	for rel := range files {
		b, err := os.ReadFile(filepath.Join(tmp, rel))
		if err != nil {
			t.Errorf("the copy of %s: %v", rel, err)
			continue
		}
		if string(b) != `{"x":"`+rel+`"}` {
			t.Errorf("the copy of %s: %q", rel, b)
		}
		// The check's New may save over its copy.
		if err := os.WriteFile(filepath.Join(tmp, rel), []byte("{}"), 0o600); err != nil {
			t.Errorf("the copy of %s is not writable: %v", rel, err)
		}
	}

	// A source its owner cannot read (0200) is one serve could not read
	// either: the check fails and names the file.
	wo := filepath.Join(regDir, "mailboxes", "c.json")
	if err := os.WriteFile(wo, []byte("{}"), 0o200); err != nil {
		t.Fatal(err)
	}
	if tmp2, err := copyDirForCheck(regDir); err == nil {
		os.RemoveAll(tmp2)
		t.Fatal("copied a file its owner cannot read")
	} else if !strings.Contains(err.Error(), "c.json") {
		t.Errorf("the error does not name the file: %v", err)
	}
}
