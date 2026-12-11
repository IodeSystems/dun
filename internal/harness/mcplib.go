package harness

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	jsclient "github.com/iodesystems/dun/clients/js"
	pyclient "github.com/iodesystems/dun/clients/python"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// A session's mcpx libraries (docs/mcpx-protocol.md "mcp.bindings"):
// the Python and JS runtimes dun embeds, written into the harness's lib
// dir under the isolation tmp (mounted read-only under --docker), and the
// generated module of each server on for it, linked beside them
// (mcpxLink). bash's environment puts them on the import paths:
//
//	PYTHONPATH=<lib>/python           from dun_mcp.servers import github
//	NODE_OPTIONS=--import <register>  import "@iodesystems/dun-mcp/servers/github"
//	NODE_PATH=<lib>/node              require("@iodesystems/dun-mcp")
//	DUN_MCP_JS=<lib>/node/@iodesystems/dun-mcp   import by path (Node < 18.19)

// mcpxPyDir and mcpxJSDir are the runtimes' dirs in lib.
func mcpxPyDir(lib string) string { return filepath.Join(lib, "python") }
func mcpxJSDir(lib string) string {
	return filepath.Join(lib, "node", "@iodesystems", "dun-mcp")
}

// mCPLib writes the runtimes into this harness's lib dir; the servers'
// modules are linked as they come up (mCPAnnounce).
func (h *Harness) mCPLib() error {
	lib := h.mcpxLibDir()
	if lib == "" {
		return nil
	}
	h.control.linkMu.Lock()
	defer h.control.linkMu.Unlock()
	if err := writeFS(pyclient.FS, "dun_mcp", filepath.Join(mcpxPyDir(lib), "dun_mcp")); err != nil {
		return err
	}
	return writeFS(jsclient.FS, ".", mcpxJSDir(lib))
}

// writeFS copies root of fsys into dir (dirs 0755, files 0644: a
// container's user reads them).
func writeFS(fsys fs.FS, root, dir string) error {
	return fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

// mcpxRelinked restores what gencache.Link replaces: the runtime's
// dun_mcp/servers/__init__.py (it loads a module not linked yet through
// mcp.bindings), over Link's empty one. Under linkMu.
func mcpxRelinked(lib, lang string) error {
	if lang != protocol.LangPython {
		return nil
	}
	b, err := fs.ReadFile(pyclient.FS, "dun_mcp/servers/__init__.py")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(mcpxPyDir(lib), "dun_mcp", "servers", "__init__.py"), b, 0o644)
}

// mCPEnv is the import paths in bash's environment; host: in front of
// dun's own values, a container (d): as they are. NODE_OPTIONS's --import
// is set only where the node takes it (Node >= 18.19 on 18, >= 20.6 on
// 20): an older node refuses to start with it, so there bash gets
// DUN_MCP_JS and NODE_PATH only, and the prompt says to import by path
// (mCPSection). A container's node is probed once (containerNode).
func (h *Harness) mCPEnv(host bool, d DockerExec) []string {
	lib := h.mcpxLibDir()
	if lib == "" {
		return nil
	}
	js := mcpxJSDir(lib)
	join := func(name, v, sep string) string {
		if old := os.Getenv(name); host && old != "" {
			return name + "=" + v + sep + old
		}
		return name + "=" + v
	}
	env := []string{
		join("PYTHONPATH", mcpxPyDir(lib), string(os.PathListSeparator)),
		join("NODE_PATH", filepath.Join(lib, "node"), string(os.PathListSeparator)),
		"DUN_MCP_JS=" + js,
	}
	hasNode, takes := true, nodeTakesImport()
	if !host {
		hasNode, takes = h.containerNode(d)
	}
	h.control.mu.Lock()
	h.control.jsByPath = hasNode && !takes
	h.control.mu.Unlock()
	if takes {
		env = append(env, join("NODE_OPTIONS", "--import "+filepath.Join(js, "register.mjs"), " "))
	}
	return env
}

// nodeProbe is `node --version` in d's image ("" when it has no node or
// the probe failed). A var for tests.
var nodeProbe = func(ctx context.Context, d DockerExec) string {
	p := DockerExec{Dir: d.Dir, Image: d.Image}
	res := p.Run(ctx, "command -v node >/dev/null 2>&1 || exit 0; node --version", nil)
	if res.Code != 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(res.Output), "\n")
	if v := strings.TrimSpace(lines[len(lines)-1]); strings.HasPrefix(v, "v") {
		return v
	}
	return ""
}

// containerNode is whether d's image has node and whether it takes
// --import: probed once a session (the root's) for each image. A probe
// that fails counts as no node.
func (h *Harness) containerNode(d DockerExec) (hasNode, takesImport bool) {
	r := h.root()
	r.control.mu.Lock()
	v, ok := r.control.nodeVersions[d.Image]
	r.control.mu.Unlock()
	if !ok {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		v = nodeProbe(ctx, d)
		cancel()
		r.control.mu.Lock()
		if r.control.nodeVersions == nil {
			r.control.nodeVersions = map[string]string{}
		}
		r.control.nodeVersions[d.Image] = v
		r.control.mu.Unlock()
	}
	if v == "" {
		return false, false
	}
	return true, nodeVersionTakesImport(v)
}

var (
	nodeImportOnce sync.Once
	nodeImportOK   bool
)

// nodeTakesImport: the host's node takes --import with module.register
// (>= 18.19 on 18, >= 20.6 on 20); true with no node (nothing to break).
func nodeTakesImport() bool {
	nodeImportOnce.Do(func() {
		nodeImportOK = true
		path, err := exec.LookPath("node")
		if err != nil {
			return
		}
		out, err := exec.Command(path, "--version").Output()
		if err != nil {
			return
		}
		nodeImportOK = nodeVersionTakesImport(strings.TrimSpace(string(out)))
	})
	return nodeImportOK
}

// nodeVersionTakesImport reads "v18.19.0".
func nodeVersionTakesImport(v string) bool {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) < 2 {
		return true
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return true
	}
	switch {
	case major > 20:
		return true
	case major == 20:
		return minor >= 6
	case major == 19:
		return false
	case major == 18:
		return minor >= 19
	}
	return false
}
