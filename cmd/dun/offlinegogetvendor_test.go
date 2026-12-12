package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestOfflineGoGetWithVendorPresent settles what `GOPROXY=off go get
// <mod>@<ver>` does on a checkout that HAS vendor/ (what `make setup`
// produces), where go's -mod default is vendor. The "Adding a new SDK
// offline" recipe in docs/dependencies.md leans on the answer.
//
// Measured on this toolchain (go1.26, warm GOMODCACHE): the go get SUCCEEDS
// offline — it updates go.mod and go.sum only. vendor/ and vendor/modules.txt
// go stale: the next build that imports the new module fails ("inconsistent
// vendoring"), and re-running `go mod vendor` (what `make setup` runs) is the
// repair. pion/webrtc v4.2.29, the version the recipe cites, is NOT in the
// host cache; go-chi/chi/v5 v5.5.0 is, and stands in for it here.
func TestOfflineGoGetWithVendorPresent(t *testing.T) {
	dir := t.TempDir()
	env := append(os.Environ(), "GOPROXY=off", "GOWORK=off")

	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return string(b)
	}

	const newMod = "github.com/go-chi/chi/v5"
	const newVer = "v5.5.0"

	write("go.mod", "module offlinegetvendor\n\ngo 1.26\n\nrequire github.com/google/uuid v1.6.0\n")
	write("main.go", "package main\n\nimport _ \"github.com/google/uuid\"\n\nfunc main() {}\n")

	// A ready checkout: go.sum written and vendor/ present, as `make setup`
	// leaves it. go mod download warms go.sum from the cache; if uuid is not
	// cached, that fails and the test skips (cold cache), per the brief.
	if _, dlErr := run("mod", "download", "github.com/google/uuid"); dlErr != nil {
		t.Skipf("cannot warm go.sum offline (cache cold for uuid?): %v", dlErr)
	}
	if out, err := run("mod", "vendor"); err != nil {
		t.Skipf("cannot vendor offline (cache cold for uuid?): %v\n%s", err, out)
	}
	if !strings.Contains(read("vendor/modules.txt"), "github.com/google/uuid") {
		t.Fatal("vendor/modules.txt does not name uuid; vendoring did not do its job")
	}

	// The offline go get, with vendor/ present.
	gout, gerr := run("get", newMod+"@"+newVer)
	if gerr != nil {
		t.Fatalf("GOPROXY=off go get %s@%s with vendor/ present failed: %v\n%s", newMod, newVer, gerr, gout)
	}
	if !strings.Contains(read("go.mod"), newMod+" "+newVer) {
		t.Fatalf("go get succeeded but go.mod does not require %s %s:\n%s", newMod, newVer, read("go.mod"))
	}
	if strings.Contains(read("vendor/modules.txt"), newMod) {
		t.Fatal("vendor/modules.txt unexpectedly names the new module; go get updated vendor/")
	}

	// The consequence of not re-running the setup: the build breaks on the
	// stale vendor/.
	write("main.go", "package main\n\nimport _ \""+newMod+"\"\n\nfunc main() {}\n")
	if bout, berr := run("build", "./..."); berr == nil {
		t.Fatalf("build with stale vendor/ unexpectedly succeeded; output:\n%s", bout)
	}

	// The repair: re-run what `make setup` runs.
	if vout, verr := run("mod", "vendor"); verr != nil {
		t.Fatalf("re-running go mod vendor failed: %v\n%s", verr, vout)
	}
	if !strings.Contains(read("vendor/modules.txt"), newMod) {
		t.Fatal("vendor/modules.txt still does not name the new module after re-vendoring")
	}
	if bout, berr := run("build", "./..."); berr != nil {
		t.Fatalf("build after re-vendoring failed: %v\n%s", bout, berr)
	}
}
