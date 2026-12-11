//go:build release

package acpgw

import (
	"embed"
	"io/fs"
)

// The desk, embedded in a release build: make desk builds desk/ into
// deskdist first. A source build has none (desk_dev.go); serve --desk DIR
// serves a built one from disk.
//
//go:embed all:deskdist
var deskdist embed.FS

// EmbeddedDesk is the desk built into this binary, if it has one.
func EmbeddedDesk() (fs.FS, bool) {
	d, err := fs.Sub(deskdist, "deskdist")
	return d, err == nil
}
