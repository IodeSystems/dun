package acpsys_test

import (
	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/acpsys"
)

// The gateway reads the system's log through acpgw.SystemLog; a Host is it.
// Asserted from an external test package: acpsys cannot import acpgw.
var _ acpgw.SystemLog = (*acpsys.Host)(nil)
