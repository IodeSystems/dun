//go:build !linux

package ragd

// Off Linux the memory budget is not read: both are 0 (unknown), so the
// budget never closes a set. max_open and idle_close still apply.
func ProcessRSS() uint64 { return 0 }
func MachineRAM() uint64 { return 0 }
