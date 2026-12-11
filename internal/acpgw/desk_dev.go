//go:build !release

package acpgw

import "io/fs"

// EmbeddedDesk is the desk built into this binary: a source build has none
// (desk_release.go); serve --desk DIR serves one from disk.
func EmbeddedDesk() (fs.FS, bool) { return nil, false }
