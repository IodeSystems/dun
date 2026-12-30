//go:build !linux

package main

// setNonDumpable is Linux's (nodump_linux.go); elsewhere nothing (macOS
// has no /proc).
func setNonDumpable() error { return nil }
