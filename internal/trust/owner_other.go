//go:build !unix

package trust

// ownerOf: no owners to check here; nothing is granted.
func ownerOf(string) (int, bool) { return 0, false }
