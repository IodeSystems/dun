//go:build !unix

package acpgw

// lockFile is a no-op where flock is not: one installer at a time is then
// the person's to keep.
func lockFile(string) (func(), error) { return func() {}, nil }
