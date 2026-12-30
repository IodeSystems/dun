package main

import "golang.org/x/sys/unix"

// setNonDumpable makes the engine non-dumpable (PR_SET_DUMPABLE 0): its
// /proc/<pid> files go to root, so a tool it runs (same uid) cannot open
// /proc/<engine>/fd/0 or fd/1 to forge dund's commands or the engine's
// events, nor ptrace it (Yama ptrace_scope 1 does not stop the fd open).
// A tool's own exec makes it dumpable again: this is the engine's alone.
// No core dump of the engine (Go writes none unless GOTRACEBACK=crash).
func setNonDumpable() error { return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }
