package harness

// The persistent shell in the session's box (aw4 i_1ma0752xe41bskdabrzvcm;
// docs/dun-acp.md "Sandboxes (as built)"). A HostShell with a Box runs
// its `sh` as an exec in agentkit's isolation box at the session's
// sandbox (internal/sandbox), never on the host: the box is opened at the
// first shell, each shell in it holds it (a shell donated to a job keeps
// it while it runs), and Close releases it, ending what was left running
// in it (a `server &`: on the host such a process outlives the session's
// shell; in a box it ends with the box).
//
// The protocol is the host shell's (exec.go): the script on stdin, the
// sentinel line on the one output pipe, stdout and stderr interleaved.
// What differs: the box agent owns the processes, so a signal goes to the
// shell's group through it, and no host pid is noted for a job's
// inspection (procstat).

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	akiso "github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/sandbox"
)

// ensureBox is the running box, opened when there is none.
func (h *HostShell) ensureBox() (*sandbox.Box, error) {
	h.boxMu.Lock()
	defer h.boxMu.Unlock()
	if h.box == nil {
		b, err := sandbox.Open(context.Background(), *h.Box)
		if err != nil {
			return nil, err
		}
		h.box = b
	}
	h.box.Hold()
	return h.box, nil
}

// releaseBox drops the shell's own hold on its box: the box ends once no
// shell in it runs either.
func (h *HostShell) releaseBox() {
	h.boxMu.Lock()
	b := h.box
	h.box = nil
	h.boxMu.Unlock()
	if b != nil {
		b.Release()
	}
}

// boxEnv is the shell's environment in the box: Env, and the blank mcp
// token (exec.go's noMCPToken). The box's own (isolation.BaseEnv: PATH,
// HOME in the box's scratch, TMPDIR) is under it.
func (h *HostShell) boxEnv() []string {
	env := make([]string, 0, len(h.Env)+1)
	for _, kv := range h.Env {
		if strings.Contains(kv, "=") && !strings.HasPrefix(kv, "=") {
			env = append(env, kv)
		}
	}
	return append(env, noMCPToken)
}

// startBoxed is start for a shell in the box. Caller holds h.mu.
func (h *HostShell) startBoxed() error {
	box, err := h.ensureBox()
	if err != nil {
		return err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		box.Release()
		return err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		box.Release()
		_ = inR.Close()
		_ = inW.Close()
		return err
	}
	// The shell outlives every call: a context of its own, never a call's
	// (a done ctx kills the exec's group). KeepBackground: what it starts
	// with & is left running when it exits (until the box ends), as a host
	// shell's is.
	bp, err := box.Exec(context.Background(), akiso.ExecSpec{
		Argv: []string{"sh"}, Dir: h.Dir, Env: h.boxEnv(),
		Stdin: inR, Stdout: pw, Stderr: pw, KeepBackground: true,
	})
	if err != nil {
		box.Release()
		_ = inR.Close()
		_ = inW.Close()
		_ = pr.Close()
		_ = pw.Close()
		return err
	}
	p := &shellProc{bp: bp, stdin: inW, buf: newShLineBuf(),
		dead: make(chan struct{}), pumped: make(chan struct{})}
	go func() {
		p.buf.pump(pr)
		_ = pr.Close()
		close(p.pumped)
	}()
	// As the host shell's waiter: code before dead, dead before any lock.
	// The pipe's write end is closed once the exec is done writing to it,
	// so the pump reaches EOF.
	go func() {
		st, werr := bp.Wait()
		_ = pw.Close()
		_ = inR.Close()
		p.code = st.Code
		if werr != nil || st.Signal != "" {
			p.code = -1
		}
		close(p.dead)
		box.Release()
	}()
	h.p = p
	return nil
}

// runOneOff runs command alone in the shell's box (sh -c, the shell's
// dir and environment), not in its persistent shell: a join's check
// (checkBackend), which must not run on the host either.
func (h *HostShell) runOneOff(ctx context.Context, command string, w io.Writer) ExecResult {
	box, err := h.ensureBox()
	if err != nil {
		return ExecResult{Code: -1, Err: err.Error()}
	}
	defer box.Release()
	var buf bytes.Buffer
	sink := io.Writer(&buf)
	if w != nil {
		sink = io.MultiWriter(&buf, w)
	}
	// One writer for both streams: agentkit then writes one at a time, in
	// the order written, as os/exec does.
	bp, err := box.Exec(ctx, akiso.ExecSpec{Argv: []string{"sh", shellFlags, command}, Dir: h.Dir, Env: h.boxEnv(),
		Stdout: sink, Stderr: sink})
	if err != nil {
		return ExecResult{Code: -1, Err: err.Error()}
	}
	st, err := bp.Wait()
	res := ExecResult{Output: buf.String(), Code: st.Code}
	switch {
	case err != nil:
		res.Code, res.Err = -1, err.Error()
	case st.Bootstrap:
		res.Code, res.Err = -1, "the box did not run it: "+st.Reason
	case ctx.Err() != nil:
		res.Code, res.Err = -1, "canceled"
	case st.Signal != "":
		res.Code = -1
	}
	return res
}

// boxedOneOff is a one-off command in a boxed shell's box (checkBackend).
type boxedOneOff struct{ shell *HostShell }

func (b boxedOneOff) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	return b.shell.runOneOff(ctx, command, w)
}

// FIFODir is where a command's stdin FIFO is made (mkStdinFIFO) so the
// shell can open it: in a box the host's temp dir is not the box's, so it
// is made in the session's jobs dir, which the box mounts. "" is the
// temp dir.
func (h *HostShell) FIFODir() string {
	if h.Box == nil {
		return ""
	}
	return h.fifoDir
}

// boxMountsFor is the session's own paths the box mounts at their own
// path: the isolation tmp (saved output, harness.json, the dunctl link,
// the mcpx runtimes),
// dunctl's binary and its control socket's directory, read-only; the jobs
// dir, the plan dir and the session's dir writable where the profile
// lets a mount outside the tree be (sandbox.Mount).
func boxMountsFor(isoTmp, bin, ctlSock, jobs, plan, sess string) []sandbox.Mount {
	var out []sandbox.Mount
	ro := func(p string) {
		if p != "" {
			out = append(out, sandbox.Mount{Path: p})
		}
	}
	rw := func(p string) {
		if p != "" {
			out = append(out, sandbox.Mount{Path: p, Write: true})
		}
	}
	ro(isoTmp)
	ro(bin)
	if ctlSock != "" && (isoTmp == "" || filepath.Dir(ctlSock) != isoTmp) {
		ro(filepath.Dir(ctlSock))
	}
	rw(jobs)
	rw(plan)
	if sess != plan {
		rw(sess)
	}
	return out
}
