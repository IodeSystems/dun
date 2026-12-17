package main

import (
	"strings"

	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// engineSandbox is the session's sandbox (harness/sandbox.go),
// for the settings event. Set once at start.
var engineSandbox sandbox.Stamp

// sandboxRef is v when it names a sandbox (one of agentkit's, or none),
// "" when it is a work-style profile's name or unset: --profile's value
// names a sandbox only as its deprecated spelling (--sandbox's before
// 2026-12-17).
func sandboxRef(v string) string {
	if sandbox.IsRef(v) || strings.EqualFold(strings.TrimSpace(v), sandbox.NoneName) {
		return strings.TrimSpace(v)
	}
	return ""
}

// sandboxWanted is the start's sandbox: --sandbox, else a --profile that
// names one (deprecated), else "" (the meta's, harness.SandboxFor).
func sandboxWanted(sandboxFlag, profileFlag string) string {
	if s := strings.TrimSpace(sandboxFlag); s != "" {
		return s
	}
	return sandboxRef(profileFlag)
}

// sandboxEvent is engineSandbox for the settings event: nil for none.
func sandboxEvent() *proto.SandboxStamp {
	if sandbox.IsNone(engineSandbox) {
		return nil
	}
	return &proto.SandboxStamp{Name: engineSandbox.Name, Revision: engineSandbox.Revision, Hash: engineSandbox.Hash}
}
