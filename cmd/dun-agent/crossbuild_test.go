package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDunAgentCrossBuilds(t *testing.T) {
	for _, pair := range [][2]string{
		{"darwin", "arm64"},
		{"linux", "amd64"},
	} {
		goos, arch := pair[0], pair[1]
		t.Run(goos+"/"+arch, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "dun-agent")
			cmd := exec.Command("go", "build", "-o", out, ".")
			cmd.Env = append(cmd.Environ(),
				"GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED=0")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("GOOS=%s GOARCH=%s build failed: %v\n%s", goos, arch, err, output)
			}
		})
	}
}
