package trigger

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"

	dunproc "github.com/iodesystems/dun/internal/proc"
)

// ShellOpts is how Shell runs a command.
type ShellOpts struct {
	// Max is what each stream is kept to.
	Max int
	// Apart: keep Stdout and Stderr apart besides Output (a render's
	// stdout is its file). Without it both go to one pipe, so Output is
	// in the order written, as exec captures them (a gate's).
	Apart bool
	// Prep, if set, adjusts the command before it starts.
	Prep func(*exec.Cmd)
}

// ShellResult is one run of Shell.
type ShellResult struct {
	// Output is both streams (in the order written unless Apart); Stdout
	// and Stderr apart (Apart only). Each is kept to Max; Dropped counts
	// the bytes of Output past it.
	Output, Stdout, Stderr string
	Dropped                int
	// Code is the exit code: -1 when it did not start or was killed.
	Code int
	// Err: it did not start, or could not be waited for.
	Err string
	// Killed: ctx ended it (its deadline, or the host closing).
	Killed bool
}

// Passed: it exited 0 on its own.
func (r ShellResult) Passed() bool { return r.Code == 0 && r.Err == "" && !r.Killed }

// Shell runs command with bash in dir: the one runner of the hosts' gates,
// watches and renders (and plansvc's done-when checks). It runs in a
// session and process group of its own (proc.Detach: no terminal, git
// never waits on an editor), stdin /dev/null, and the whole group is
// killed when ctx ends and once it exits (what it left behind).
func Shell(ctx context.Context, dir, command string, o ShellOpts) ShellResult {
	cmd := dunproc.Detach(exec.Command("bash", "-c", command))
	cmd.Dir = dir
	if o.Prep != nil {
		o.Prep(cmd)
	}
	all, out, errb := &capBuf{n: o.Max}, &capBuf{n: o.Max}, &capBuf{n: o.Max}
	if o.Apart {
		cmd.Stdout, cmd.Stderr = io.MultiWriter(all, out), io.MultiWriter(all, errb)
	} else {
		cmd.Stdout, cmd.Stderr = all, all // one writer: one pipe, in order
	}
	cmd.WaitDelay = time.Second
	res := func(code int, err string, killed bool) ShellResult {
		return ShellResult{Output: all.String(), Stdout: out.String(), Stderr: errb.String(), Dropped: all.dropped,
			Code: code, Err: err, Killed: killed}
	}
	if err := cmd.Start(); err != nil {
		return ShellResult{Code: -1, Err: err.Error()}
	}
	kill := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
		kill() // what it left behind
	case <-ctx.Done():
		kill()
		<-done
		return res(-1, "", true)
	}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		if c := ee.ExitCode(); c >= 0 {
			return res(c, "", false)
		}
		return res(-1, "", false)
	case err != nil:
		return res(-1, err.Error(), false)
	}
	return res(0, "", false)
}

// capBuf keeps the first n bytes written to it and counts the rest.
type capBuf struct {
	mu      sync.Mutex // stdout and stderr are copied apart, and Output takes both
	b       bytes.Buffer
	n       int
	dropped int
}

func (c *capBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := max(c.n-c.b.Len(), 0)
	if room < len(p) {
		c.dropped += len(p) - room
	}
	c.b.Write(p[:min(len(p), room)])
	return len(p), nil
}

func (c *capBuf) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}
