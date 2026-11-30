package harness

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
)

// cheapDiagCap is how many of a cheap parser check's error lines a write
// result carries; the rest are dropped, so a wall of errors stays short.
const cheapDiagCap = 10

// cheapDiagLookPath resolves a tool for cheapDiag; a test swaps it to model
// an absent toolchain.
var cheapDiagLookPath = exec.LookPath

// cheapDiag runs the cheap parser check for the file at path — gofmt -e for
// .go, python -m py_compile for .py, node --check for .js — and returns its
// error lines, capped at cheapDiagCap. It is the diagnostic fallback for a
// file the bundled code server does not cover. It returns no lines when the
// check is clean, the tool is not installed, or the file's language has no
// cheap check. It reports the errors a check prints on failure, never the
// formatted source gofmt prints on success.
func cheapDiag(ctx context.Context, path string) []string {
	var name string
	var args []string
	switch filepath.Ext(path) {
	case ".go":
		name, args = "gofmt", []string{"-e", path}
	case ".py":
		name, args = "python3", []string{"-m", "py_compile", path}
	case ".js":
		name, args = "node", []string{"--check", path}
	default:
		return nil
	}
	bin, err := cheapDiagLookPath(name)
	if err != nil {
		return nil
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		return nil // clean: the check printed nothing to report
	}
	return capLines(splitLines(stderr.String()), cheapDiagCap)
}

// capLines returns the first n of lines, all of it when there are fewer.
func capLines(lines []string, n int) []string {
	if len(lines) > n {
		return lines[:n]
	}
	return lines
}
