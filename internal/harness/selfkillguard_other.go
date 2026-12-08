//go:build !linux && !darwin

package harness

// procEntry reads nothing here: the guard sees no ancestors and refuses
// nothing on an OS it cannot read the process table of.
func procEntry(int) (int, string, string, bool) { return 0, "", "", false }
