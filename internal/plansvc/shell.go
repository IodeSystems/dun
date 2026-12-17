package plansvc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// ShellRunner runs a command with bash in dir, in a process group of its
// own that ctx's end kills, each stream kept apart and capped (1 MiB each,
// and Output both, in the order written). The hosts' one runner for
// done-when checks, watches and artifacts' renders: the gateway's and
// dund's. It is not confined: isolation profiles are not enforced on
// these commands yet (i_1ma0752xe41bskdabrzvcm; docs/sessions.md "Watches
// and artifacts").
func ShellRunner(dir string) Runner {
	return RunnerFunc(func(ctx context.Context, command string) ExecResult { return runShell(ctx, dir, command) })
}

const shellCap = 1 << 20

type capBuf struct {
	mu sync.Mutex // stdout and stderr are copied apart, and Output takes both
	b  bytes.Buffer
	n  int
}

func (c *capBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.n - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func runShell(ctx context.Context, dir, command string) ExecResult {
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	all, out, errb := &capBuf{n: shellCap}, &capBuf{n: shellCap}, &capBuf{n: shellCap}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(all, out), io.MultiWriter(all, errb)
	cmd.WaitDelay = time.Second
	res := func(code int, failed bool, err string) ExecResult {
		return ExecResult{Output: all.b.String(), Code: code, Failed: failed, Err: err, Streams: true, Stdout: out.b.String(), Stderr: errb.b.String()}
	}
	if err := cmd.Start(); err != nil {
		return ExecResult{Code: -1, Err: err.Error(), Failed: true}
	}
	kill := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
		kill() // what it left behind
	case <-ctx.Done():
		kill()
		<-done
		return res(-1, true, "")
	}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return res(ee.ExitCode(), true, "")
	case err != nil:
		return res(-1, true, err.Error())
	}
	return res(0, false, "")
}
