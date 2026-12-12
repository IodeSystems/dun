//go:build !unix

package acpgw

import "os"

// fileOwner is not known here: a file is then told apart by its size and
// modification time only, and dun-acp installs no release over a dun.
func fileOwner(os.FileInfo) (uid int, ino uint64, ok bool) { return 0, 0, false }
