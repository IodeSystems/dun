package ctl

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// A socket found by path takes a token only when it is this user's and
// its dir is not writable by others (sticky, as /tmp, is fine).
func TestCheckSocket(t *testing.T) {
	d := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "s.sock")
	ln, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	defer os.Chmod(d, 0o700)
	if err := CheckSocket(p); err != nil {
		t.Errorf("own socket: %v", err)
	}
	os.Chmod(d, 0o777)
	if err := CheckSocket(p); err == nil {
		t.Error("a dir others may write: taken")
	}
	os.Chmod(d, os.ModeSticky|0o777)
	if err := CheckSocket(p); err != nil {
		t.Errorf("sticky dir: %v", err)
	}
	f := filepath.Join(d, "plain")
	os.WriteFile(f, nil, 0o600)
	if err := CheckSocket(f); err == nil {
		t.Error("a plain file: taken")
	}
	// FromEnv's path lookup skips a socket in an open dir.
	os.Chmod(d, 0o777)
	if e := FromEnv("", func(k string) string { return map[string]string{"DUN_SESSION": "s1", "DUN_HOME": t.TempDir()}[k] }); e.Sock != "" {
		t.Errorf("found %s", e.Sock)
	}
}
