package harness

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// exposedDundSockets are the dund socket dirs a container with args can
// reach: under a bind mount's source, with no tmpfs on the same place
// in the container.
func exposedDundSockets(args []string) []string {
	type bind struct{ src, dst string }
	var binds []bind
	var tmpfs []string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-v":
			f := strings.Split(args[i+1], ":")
			binds = append(binds, bind{f[0], f[1]})
		case "--mount":
			if dst, ok := strings.CutPrefix(args[i+1], "type=tmpfs,destination="); ok {
				tmpfs = append(tmpfs, dst)
			}
		}
	}
	var out []string
	for _, dir := range dundSocketDirs() {
		for _, b := range binds {
			rel, err := filepath.Rel(b.src, dir)
			if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
				continue
			}
			at := path.Join(b.dst, filepath.ToSlash(rel))
			hidden := false
			for _, t := range tmpfs {
				if at == t || strings.HasPrefix(at, t+"/") {
					hidden = true
				}
			}
			if !hidden {
				out = append(out, dir+" at "+at)
			}
		}
	}
	return out
}

// A session container mounts no dund socket: a workspace or an extra
// mount that contains DUN_HOME (or $DUN_MCP_SOCK's dir) gets a tmpfs on
// it. Its calls reach dund only through its engine's ctl.sock, as that
// session (docs/security.md "Inside a session").
func TestDockerExecMountsNoDundSocket(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "ws", ".dun")
	mcp := filepath.Join(root, "ws", "run", "mcp.sock")
	for _, d := range []string{home, filepath.Dir(mcp), filepath.Join(home, "plans", "p"), filepath.Join(root, "elsewhere")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DUN_HOME", home)
	t.Setenv("DUN_MCP_SOCK", mcp)
	session := DockerExec{Image: "i", TmpDir: filepath.Join(root, "tmp"), SockDir: filepath.Join(root, "sock"),
		JobsDir: filepath.Join(home, "jobs", "s"), PlanDir: filepath.Join(home, "plans", "p"), SessionDir: filepath.Join(home, "sessions", "s")}
	for name, d := range map[string]DockerExec{
		"workspace elsewhere":   {Dir: filepath.Join(root, "elsewhere")},
		"workspace is $HOME":    {Dir: filepath.Join(root, "ws")},
		"workspace is DUN_HOME": {Dir: home},
		"an extra mount of ~": {Dir: filepath.Join(root, "elsewhere"),
			ExtraMounts: []mcpserver.MountSpec{{Source: root, Name: "home"}}},
	} {
		d.Image, d.TmpDir, d.SockDir, d.JobsDir, d.PlanDir, d.SessionDir = session.Image, session.TmpDir, session.SockDir, session.JobsDir, session.PlanDir, session.SessionDir
		args := d.runArgs("n", "true")
		if bad := exposedDundSockets(args); len(bad) > 0 {
			t.Errorf("%s: a dund socket dir is mounted: %v\n%v", name, bad, args)
		}
	}
	// Nothing to hide: no tmpfs.
	d := session
	d.Dir = filepath.Join(root, "elsewhere")
	if a := strings.Join(d.runArgs("n", "true"), " "); strings.Contains(a, "tmpfs") {
		t.Errorf("a tmpfs with no dund socket under a mount: %s", a)
	}
}
