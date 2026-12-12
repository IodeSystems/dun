// fakedun is a dun for internal/acpgw's tests, built by `make
// test-fixtures` (not by the tests) as a release build of a given version
// (-tags release, -X main.version=…) or a source build (-X main.srcDir=…),
// so its build information is what a real one's is. It is a dun from before
// dun update: `--version` prints its version, `acp` answers an ACP
// initialize with it, `update` is an unknown command.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

var (
	version = "v0.0.0"
	srcDir  = "" // a source build names its checkout
)

func main() {
	_ = srcDir
	a := os.Args[1:]
	switch {
	case len(a) > 0 && a[0] == "--version":
		fmt.Println("dun " + version)
	case len(a) > 0 && a[0] == "acp":
		acp()
	case len(a) > 0:
		fmt.Fprintf(os.Stderr, "dun: unknown command %q — for a headless task: dun -p %q\n", a[0], a[0])
		os.Exit(2)
	}
}

// acp answers initialize and reads until stdin closes.
func acp() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Method != "initialize" {
			continue
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{
			"protocolVersion":   1,
			"agentInfo":         map[string]any{"name": "dun", "version": version},
			"agentCapabilities": map[string]any{"loadSession": true},
		}})
	}
}
