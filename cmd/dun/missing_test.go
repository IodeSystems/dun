package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/release"
)

// toolsHome is a DUN_HOME with no tools and a PATH with only a go, every
// override unset.
func toolsHome(t *testing.T) (bin string) {
	t.Helper()
	bin = t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("DUN_HOME", t.TempDir())
	for _, s := range release.Supported {
		t.Setenv(mcpserver.ToolEnv(s.Name), "")
	}
	return bin
}

// toolFinding is the first "tool" finding about name.
func toolFinding(t *testing.T, d *doctor, name string) finding {
	t.Helper()
	for _, f := range d.found {
		if f.area == "tool" && strings.HasPrefix(f.detail, name+":") {
			return f
		}
	}
	t.Fatalf("no %s finding: %+v", name, d.found)
	return finding{}
}

// doctor: a missing raglit is a warn with the exact step, a go install of
// its iodesystems module into its managed directory; --fix on a build that
// is not a release installs nothing (raglit is opt-in).
func TestDoctor_MissingToolAndFix(t *testing.T) {
	toolsHome(t)
	for _, fix := range []bool{false, true} {
		d := &doctor{fix: fix}
		var installed []string
		old := goInstall
		goInstall = func(module, dir string) (string, error) { installed = append(installed, module); return dir, nil }
		d.tools()
		goInstall = old
		if f := toolFinding(t, d, "raglit"); f.level != "warn" || !strings.Contains(f.fix, "go install "+installModule("raglit")) ||
			!strings.Contains(f.detail, "not installed (dun looks in "+mcpserver.ToolsDir()) {
			t.Errorf("fix=%v: %+v", fix, f)
		}
		if len(installed) != 0 {
			t.Errorf("fix=%v go-installed %q", fix, installed)
		}
	}
}

// The doctor lines for each source: pinned, your build (an override),
// unused copies on PATH and beside dun, and missing.
func TestDoctor_ToolSources(t *testing.T) {
	bin := toolsHome(t)
	pin := mcpserver.PinVersion("raglit")
	pinned := mcpserver.PinnedPath("raglit", pin)
	os.MkdirAll(filepath.Dir(pinned), 0o755)
	os.WriteFile(pinned, []byte("#!/bin/sh\n"), 0o755)
	onPath := filepath.Join(bin, "raglit")
	os.WriteFile(onPath, []byte("#!/bin/sh\n"), 0o755)
	// A copy beside dun (here, the test binary), as doctor --fix left them.
	exe, err := buildinfo.SelfExe()
	if err != nil {
		t.Fatal(err)
	}
	beside := filepath.Join(filepath.Dir(exe), "raglit")
	if err := os.WriteFile(beside, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Skip(err)
	}
	defer os.Remove(beside)

	d := &doctor{}
	d.tools()
	lines := map[string]finding{}
	for _, f := range d.found {
		if f.area == "tool" {
			lines[f.detail] = f
		}
	}
	file := mcpserver.UserServersFile()
	for detail, want := range map[string]finding{
		"raglit: pinned " + pin + " at " + pinned: {level: "ok"},
		"raglit: " + onPath + " is unused (dun uses " + pinned + ")": {level: "ok",
			fix: "rm " + onPath + " — or, to keep using it, set tools.raglit.path to it in " + file},
		"raglit: " + beside + " is unused (dun uses " + pinned + ")": {level: "ok",
			fix: "rm " + beside + " — or, to keep using it, set tools.raglit.path to it in " + file},
	} {
		f, ok := lines[detail]
		if !ok || f.level != want.level || (want.fix != "" && f.fix != want.fix) {
			t.Errorf("want %s %q → %q; got %+v (found: %v)", want.level, detail, want.fix, f, ok)
		}
	}
	if len(lines) != 4 { // + git
		t.Errorf("tool lines: %+v", d.found)
	}

	// A config override is your build.
	mine := filepath.Join(t.TempDir(), "raglit")
	os.WriteFile(mine, []byte("#!/bin/sh\n"), 0o755)
	b, _ := json.Marshal(map[string]any{"tools": map[string]any{"raglit": map[string]string{"path": mine}}})
	os.WriteFile(file, b, 0o600)
	d = &doctor{}
	d.tools()
	if f := toolFinding(t, d, "raglit"); f.level != "ok" || f.detail != "raglit: your build at "+mine+" (from tools.raglit.path in "+file+")" {
		t.Errorf("config override: %+v", f)
	}

	// An env override wins, and doctor says dund sees it only if started with it.
	t.Setenv("DUN_RAGLIT", onPath)
	d = &doctor{}
	d.tools()
	f := toolFinding(t, d, "raglit")
	if f.detail != "raglit: your build at "+onPath+" (from $DUN_RAGLIT)" || !strings.Contains(f.fix, "only when dund was started with it") {
		t.Errorf("env override: %+v", f)
	}
}
