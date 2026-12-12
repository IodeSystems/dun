package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundcli"
)

// A dund that takes the connection and does not answer: doctor says
// whether its process exists and when its log last moved, not only "no
// answer" (2026-12-11).
func TestDoctorDundNoAnswer(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "dr") // a short path: a unix socket's limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("DUN_HOME", home)
	old := doctorDundWait
	doctorDundWait = 200 * time.Millisecond
	t.Cleanup(func() { doctorDundWait = old })
	ln, err := net.Listen("unix", dundcli.Socket(home))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // held open, never answered
		}
	}()
	if err := os.WriteFile(filepath.Join(home, "dund.log"), []byte("dund: serving\nraglit: queue q: job 7: sql: database is closed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &doctor{}
	d.dund()
	var got string
	for _, f := range d.found {
		if f.area == "dund" {
			got = f.level + " " + f.detail + " | " + f.fix
		}
	}
	for _, want := range []string{"fail no answer at", "no pidfile", "dund.log last written", "its last line: raglit: queue q: job 7"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q: %s", want, got)
		}
	}
}
