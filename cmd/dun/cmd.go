package main

import "github.com/iodesystems/dun/internal/ctlmain"

// cmd is dunctl (internal/ctlmain): dun run by that name.
func cmd(args []string) int { return ctlmain.Main(args) }

// isCtlName: argv0 names dunctl (dunctl, dunctl.exe), the binary's
// model-facing name.
func isCtlName(argv0 string) bool { return ctlmain.IsCmdName(argv0) }
