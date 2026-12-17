package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunhome"
)

// Dev self-update — a source-stamped `dun` rebuilds itself in place when the
// tree changed. Since 2026-12-11 the check and the build run beside the
// start, and the NEXT start runs the new build (docs/decisions.md,
// "Startup: instant, and every phase timed"); DUN_AUTOBUILD=wait is the
// old way: check, rebuild and re-exec before the start. Guards:
//
//   - srcDir is stamped ONLY by `make build|install` (-ldflags -X main.srcDir).
//     A released `go install …@version` leaves it empty → self-update is a no-op.
//   - DUN_CHILD is set on every spawned subprocess → children never rebuild.
//   - DUN_AUTOBUILD_DONE guards the one re-exec after a rebuild (no loop).
//   - DUN_NO_AUTOBUILD=1 disables it entirely.
//   - A build failure (e.g. a dirty tree that doesn't compile) is non-fatal:
//     warn and run the current binary.

// srcDir is the module directory, stamped at build time (see Makefile). Empty
// for released/plain builds → self-update disabled.
var srcDir = ""

func selfUpdate(say func(string)) {
	if buildinfo.SrcDir == "" ||
		os.Getenv("DUN_CHILD") != "" ||
		os.Getenv("DUN_AUTOBUILD_DONE") != "" ||
		os.Getenv("DUN_NO_AUTOBUILD") == "1" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	st, err := os.Stat(exe)
	if err != nil {
		return
	}
	// DUN_AUTOBUILD=wait: the old way, the check and the rebuild before
	// this start, and the new build re-executed.
	if os.Getenv("DUN_AUTOBUILD") == "wait" {
		if !sourceNewerThan(buildinfo.SrcDir, st.ModTime()) {
			return // up to date (or can't tell) — proceed normally
		}
		fmt.Fprintln(os.Stderr, "dun: source changed — rebuilding…")
		if _, err := rebuildDun(buildinfo.SrcDir, exe); err != nil {
			fmt.Fprintf(os.Stderr, "dun: rebuild failed (%v) — running the current binary\n", err)
			return
		}
		// Re-exec the freshly built binary with the same args; the guard stops a loop.
		env := append(os.Environ(), "DUN_AUTOBUILD_DONE=1")
		if err := syscall.Exec(exe, os.Args, env); err != nil {
			fmt.Fprintf(os.Stderr, "dun: re-exec failed (%v) — running the current binary\n", err)
		}
		return
	}
	// The default: the check walks the tree beside the start, never before
	// it (Carl 2026-12-11, "dun starting should be INSTANT"; measured 1.08s
	// on a source build before the "source changed" line). A stale binary
	// is rebuilt in the background, in a process of its own, and the next
	// start runs it; this one runs the build it is.
	go func() {
		defer startClock.Span("source staleness check")()
		if !sourceNewerThan(buildinfo.SrcDir, st.ModTime()) {
			return
		}
		log, err := backgroundRebuild(buildinfo.SrcDir, exe)
		if say != nil {
			if err != nil {
				say(fmt.Sprintf("dun: source changed — not rebuilt: %v", err))
			} else {
				say("dun: source changed — rebuilding in the background; the next start runs the new build (" + log + ")")
			}
		}
	}()
}

// backgroundRebuild starts `go build` for exe from srcDir in its own
// session (it outlives this process: a -p run ends long before a build),
// output to $DUN_HOME/logs/rebuild.log, unless one is running already
// (rebuild.lock, taken for 10 minutes at most). It builds beside exe and
// renames over it, so a start in between runs the old binary whole.
func backgroundRebuild(srcDir, exe string) (string, error) {
	dir := filepath.Join(dunhome.Dir(), "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	logPath := filepath.Join(dir, "rebuild.log")
	lock := filepath.Join(dir, "rebuild.lock")
	if st, err := os.Stat(lock); err == nil && time.Since(st.ModTime()) > 10*time.Minute {
		_ = os.Remove(lock) // a build that died holding it
	}
	lf, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return logPath, nil // one is running: it builds the same tree
	}
	lf.Close()
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = os.Remove(lock)
		return "", err
	}
	defer out.Close()
	ver := gitDescribe(srcDir)
	tmp := exe + ".rebuild"
	// sh: the build, then the rename and the lock's removal, whatever this
	// process does meanwhile.
	script := `go build -o "$1" -ldflags "-X main.version=$2 -X main.srcDir=$3" ./cmd/dun && mv -f "$1" "$4"; rc=$?; rm -f "$5"; exit $rc`
	cmd := exec.Command("sh", "-c", script, "sh", tmp, ver, srcDir, exe, lock)
	cmd.Dir = srcDir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(os.Environ(), "DUN_CHILD=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(lock)
		return "", err
	}
	_ = cmd.Process.Release()
	return logPath, nil
}

// rebuildDun rebuilds the dun binary at `exe` from srcDir (version + source
// stamped) and returns the new version. Shared by selfUpdate and the launcher's
// central builder (launcher.go).
func rebuildDun(srcDir, exe string) (string, error) {
	ver := gitDescribe(srcDir)
	build := exec.Command("go", "build",
		"-o", exe,
		"-ldflags", "-X main.version="+ver+" -X main.srcDir="+srcDir,
		"./cmd/dun")
	build.Dir = srcDir
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return "", err
	}
	return ver, nil
}

// sourceNewerThan reports whether any source file that goes into dun's build is
// newer than t — dir itself, plus every LOCAL `replace` target in its go.mod.
//
// The second half is not a nicety: dun's engine (agentkit) is a replaced module
// living outside this tree, so a check that walked only dir would call the
// binary fresh after an agentkit-only edit and never rebuild. That is exactly
// how a two-week-old engine keeps running against today's source. tools/dun.sh
// reads the same replace lines for the same reason; the two must agree.
func sourceNewerThan(dir string, t time.Time) bool {
	for _, d := range append([]string{dir}, localReplaceDirs(dir)...) {
		if treeNewerThan(d, t) {
			return true
		}
	}
	return false
}

// treeNewerThan reports whether any build input under one directory is newer
// than t. .git and friends are pruned, as is any SUBdirectory carrying its own
// go.mod — a nested module (tools/ttydrive) is a separate build, not this one.
//
// In a repository the files are the ones the repository lists (tracked, and
// untracked but not ignored: `ls-files -co --exclude-standard`), not a walk:
// an ignored directory of run output (examples/harbor/jobs, 21,000
// directories) made the walk 0.8-8s, cold cache to warm (2026-12-11).
func treeNewerThan(dir string, t time.Time) bool {
	if files, ok := repoFiles(dir); ok {
		return listedNewerThan(dir, files, t)
	}
	newer := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || newer {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata":
				return filepath.SkipDir
			}
			if path != dir {
				if _, e := os.Stat(filepath.Join(path, "go.mod")); e == nil {
					return filepath.SkipDir
				}
				// A repository or worktree of its own (a .git file or
				// directory: .claude/worktrees/*, a scratch checkout) is
				// another tree's source, not this build's.
				if _, e := os.Lstat(filepath.Join(path, ".git")); e == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !buildInput(d.Name()) {
			return nil
		}
		if info, e := d.Info(); e == nil && info.ModTime().After(t) {
			newer = true
		}
		return nil
	})
	return newer
}

// repoFiles is the files the repository at dir lists under dir, relative
// to it; false when dir is in no repository (or the command is not here).
func repoFiles(dir string) ([]string, bool) {
	cmd := exec.Command("git", "ls-files", "-z", "-co", "--exclude-standard")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, filepath.FromSlash(f))
		}
	}
	return files, true
}

// listedNewerThan is treeNewerThan over a repository's list: the build
// inputs, less those of a nested module (a directory below dir with its
// own go.mod) or under testdata or node_modules.
func listedNewerThan(dir string, files []string, t time.Time) bool {
	nested := map[string]bool{}
	for _, f := range files {
		if filepath.Base(f) == "go.mod" && filepath.Dir(f) != "." {
			nested[filepath.Dir(f)] = true
		}
	}
	inNested := func(f string) bool {
		for d := filepath.Dir(f); d != "." && d != string(filepath.Separator); d = filepath.Dir(d) {
			switch filepath.Base(d) {
			case "testdata", "node_modules":
				return true
			}
			if nested[d] {
				return true
			}
		}
		return false
	}
	for _, f := range files {
		if !buildInput(filepath.Base(f)) || inNested(f) {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, f)); err == nil && info.ModTime().After(t) {
			return true
		}
	}
	return false
}

// localReplaceDirs returns the absolute directories named by filesystem-path
// `replace` targets in dir/go.mod (both the single-line and the block form).
// Module-to-module replacements have no directory and are skipped, as are
// targets that no longer exist. Deliberately a line scan rather than a go.mod
// parser: the answer is needed before the build, from a tree that may not
// compile, and the shape being matched is one token after "=>".
func localReplaceDirs(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{dir: true}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		_, rhs, ok := strings.Cut(line, "=>")
		if !ok {
			continue
		}
		fields := strings.Fields(rhs)
		if len(fields) == 0 {
			continue
		}
		p := fields[0]
		// A local replace is a filesystem path: absolute, or ./ ../ relative.
		if !filepath.IsAbs(p) && !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../") {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		if st, e := os.Stat(p); e != nil || !st.IsDir() {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// buildInput reports whether a filename affects the compiled binary (Go source,
// go.mod/sum, and the embedded web assets).
func buildInput(name string) bool {
	switch name {
	case "go.mod", "go.sum":
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go", ".html", ".css", ".js":
		return true
	}
	return false
}

// gitDescribe returns a version stamp for the rebuild; "dev" if git is absent.
func gitDescribe(dir string) string {
	cmd := exec.Command("git", "describe", "--tags", "--match", "v[0-9]*", "--always", "--dirty") // never a rolling tag (unstable, beta-channel, the old beta)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "dev"
	}
	return strings.TrimSpace(string(out))
}
