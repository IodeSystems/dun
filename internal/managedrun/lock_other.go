//go:build !unix

package managedrun

// Without flock nothing is held: the updater keeps current and previous
// only, as before.
func holdShared(string) func() { return func() {} }

func tryExclusive(string) (bool, func()) { return false, func() {} }
