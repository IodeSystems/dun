package ragd

import (
	"bufio"
	"os"
	"strings"
)

// procKB reads a "Key:  N kB" line of a /proc file, in bytes; 0 when absent.
func procKB(path, key string) uint64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), key+":"); ok {
			var n uint64
			for _, c := range strings.TrimSpace(rest) {
				if c < '0' || c > '9' {
					break
				}
				n = n*10 + uint64(c-'0')
			}
			return n << 10
		}
	}
	return 0
}

// ProcessRSS is this process's resident set size in bytes; 0 unknown.
func ProcessRSS() uint64 { return procKB("/proc/self/status", "VmRSS") }

// MachineRAM is the machine's RAM in bytes; 0 unknown.
func MachineRAM() uint64 { return procKB("/proc/meminfo", "MemTotal") }
