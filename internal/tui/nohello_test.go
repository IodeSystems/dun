package tui

import (
	"bufio"
	"io"
	"net"
	"testing"
	"time"
)

// A dund that takes the connection and never answers the hello is told
// apart from an older build (which answers with an error): attachSession
// then says it does not answer, instead of waiting a create's minutes.
func TestCheckDundBuildNoHello(t *testing.T) {
	mine, theirs := net.Pipe()
	defer mine.Close()
	defer theirs.Close()
	go func() { _, _ = io.Copy(io.Discard, theirs) }()
	ac := &attachConn{c: mine, wait: 100 * time.Millisecond}
	notes, reexec := checkDundBuild(ac, bufio.NewScanner(mine))
	if !ac.noHello {
		t.Fatal("no hello reply was not noticed")
	}
	if len(notes) != 0 || reexec != "" {
		t.Fatalf("a mute dund was taken for a build to note: %q %q", notes, reexec)
	}
}
