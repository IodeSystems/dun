package main

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// The engine is non-dumpable: another process of the same uid (a tool it
// runs is one) cannot open /proc/<engine>/fd/1 or fd/0 to write lines into
// dund's read side or the engine's commands. What dund reads of an engine
// (verifyEngine's cmdline, procstat's stat) still reads.
func TestEngineFdsClosedToTheSameUid(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip("no /proc here")
	}
	llm := httptest.NewServer(http.NotFoundHandler()) // no turn: the start is the test
	defer llm.Close()
	home := t.TempDir()
	cmd := exec.Command(testDun(t), "--engine", "--no-suggest")
	cmd.Dir = t.TempDir()
	cmd.Env = append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
		"DUN_URL="+llm.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stdin.Close()
		_ = cmd.Process.Kill() // this test's own engine, by its handle
		_ = cmd.Wait()
	}()
	// Its first line: main has run past setNonDumpable.
	first := make(chan error, 1)
	go func() {
		_, err := bufio.NewReader(stdout).ReadString('\n')
		first <- err
		_, _ = io.Copy(io.Discard, stdout)
	}()
	if err := testwait.Recv(t, "the engine's first line", 0, first); err != nil {
		t.Fatalf("the engine wrote nothing: %v", err)
	}
	dir := "/proc/" + strconv.Itoa(cmd.Process.Pid)
	for _, fd := range []string{"/fd/1", "/fd/0"} {
		f, err := os.OpenFile(dir+fd, os.O_WRONLY, 0)
		if err == nil {
			f.Close()
			t.Fatalf("%s opened for writing by the same uid", fd)
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("%s: %v, want permission denied", fd, err)
		}
	}
	for _, f := range []string{"/cmdline", "/stat"} {
		if _, err := os.ReadFile(dir + f); err != nil {
			t.Fatalf("dund reads %s of an engine: %v", f, err)
		}
	}
}
