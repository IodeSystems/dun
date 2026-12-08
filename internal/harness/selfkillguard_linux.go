//go:build linux

package harness

import (
	"os"
	"strconv"
	"strings"
)

// procEntry reads /proc/<pid>/stat for the parent and the name (comm: the
// first 15 bytes of the executable's name, which is what pkill and killall
// match without -f) and /proc/<pid>/cmdline for the argv.
func procEntry(pid int) (ppid int, name, cmdline string, ok bool) {
	dir := "/proc/" + strconv.Itoa(pid)
	b, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return 0, "", "", false
	}
	s := string(b)
	// The comm (field 2) is in parens and may itself hold spaces and a
	// closing paren: the fields resume after the LAST ')'.
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return 0, "", "", false
	}
	fields := strings.Fields(s[close+1:])
	// After ')': field 3 (state), then field 4 (ppid).
	if len(fields) < 2 {
		return 0, "", "", false
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", "", false
	}
	if cl, err := os.ReadFile(dir + "/cmdline"); err == nil {
		cmdline = string(cl)
	}
	return ppid, s[open+1 : close], cmdline, true
}
