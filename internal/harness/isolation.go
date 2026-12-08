package harness

// SetExec swaps the exec backend at runtime (e.g. host ↔ Docker) and rebuilds
// the tool set so the change takes effect immediately.
func (h *Harness) SetExec(backend ExecBackend) {
	h.srvMu.Lock()
	h.cfg.Exec = backend
	h.srvMu.Unlock()
	h.applyTools()
}

// Rehoist reconfigures the workspace layer atomically: workspace path, exec
// backend, and worktree. This is the right primitive for /worktree new and
// /docker on — they change where the agent's feet are and must update all
// three together so the agent doesn't split across directories.
//
// dockerOn controls the exec backend: true → DockerExec with cfg.DockerImage,
// false → HostExec. Both use the new workspace path and cfg.ExtraMounts.
func (h *Harness) Rehoist(workspace string, wt *Worktree, dockerOn bool) {
	h.srvMu.Lock()
	h.cfg.Workspace = workspace
	h.cfg.Worktree = wt
	image := dockerImageOrDefault(h.cfg.DockerImage)
	mounts := h.cfg.ExtraMounts
	h.srvMu.Unlock()
	var b ExecBackend
	if dockerOn {
		b = DockerExec{Dir: workspace, Image: image, Network: true, ExtraMounts: mounts, TmpDir: h.isoTmp()}
	} else {
		// Host: persistent shell so exports survive between exec calls while
		// the working directory resets to the project root each time.
		b = &HostShell{Dir: workspace}
	}
	// Outside srvMu: withExecEnv reads the backend under it (mcpxBase),
	// which a server's announce goroutine does too; it read it unlocked
	// while this wrote it (i_1m7x2eyh3ds49p8tnnts27, 2026-12-07).
	b = h.withExecEnv(b)
	h.srvMu.Lock()
	old := h.cfg.Exec
	h.cfg.Exec = b
	h.srvMu.Unlock()
	// The outgoing backend's shell is nobody's now. Closed in the background
	// because Close waits on the shell's lock, and a command may still be
	// running in it — rehoisting must not block on someone else's build.
	if old, ok := old.(*HostShell); ok {
		go old.Close()
	}
	h.restoreIsoTmp()
	h.applyTools()
}

// DefaultIsolationImage is the image /isolate docker uses until
// /isolate docker image names another.
const DefaultIsolationImage = "golang:1.23"

func dockerImageOrDefault(image string) string {
	if image == "" {
		return DefaultIsolationImage
	}
	return image
}

// DockerImage is the image /isolate docker runs commands in (and sub-agents
// with isolation docker), the default when none was chosen.
func (h *Harness) DockerImage() string {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	return dockerImageOrDefault(h.cfg.DockerImage)
}

// SetDockerImage chooses the image for /isolate docker and for sub-agents. A
// session already running commands in Docker switches to it at once.
func (h *Harness) SetDockerImage(image string) {
	h.srvMu.Lock()
	h.cfg.DockerImage = image
	d, isDocker := h.cfg.Exec.(DockerExec)
	if isDocker {
		d.Image = image
		h.cfg.Exec = d
	}
	h.srvMu.Unlock()
	if isDocker {
		h.applyTools()
	}
}

// IsDocker reports whether the current exec backend is DockerExec.
func (h *Harness) IsDocker() bool {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	_, ok := h.cfg.Exec.(DockerExec)
	return ok
}

// SetWorktree swaps the worktree at runtime and rebuilds the tool set.
// Deprecated: use Rehoist to change workspace + exec + worktree together.
func (h *Harness) SetWorktree(wt *Worktree) {
	h.srvMu.Lock()
	h.cfg.Worktree = wt
	h.srvMu.Unlock()
	h.applyTools()
}
