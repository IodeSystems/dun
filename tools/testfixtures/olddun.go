package main

// oldDunJob: internal/acpgw's release install tests (releaseinstall_test.go)
// need a dun from before dun update whose build information is a real
// release's: oldDunSrc built as release v0.19.0 and v0.20.3 (the artifact a
// fake signed release serves) and as a source build. It runs nothing but
// itself: `--version`, `acp` (answers initialize with its version), and
// any other word is an unknown command, as v0.19.0's `update` is.
func oldDunJob() job {
	return job{names: []string{"acpgw-olddun-v0.19.0", "acpgw-olddun-v0.20.3", "acpgw-olddun-src"},
		do: func(b *builder, c *jobCtx) error {
			dir, err := b.src("olddun")
			if err != nil {
				return err
			}
			if err := writeFiles(dir, map[string]string{"go.mod": "module example.com/olddun\n\ngo 1.22\n", "main.go": oldDunSrc}); err != nil {
				return err
			}
			for _, args := range [][]string{
				{"-trimpath", "-buildvcs=false", "-tags", "release", "-ldflags", "-X main.version=v0.19.0"},
				{"-trimpath", "-buildvcs=false", "-tags", "release", "-ldflags", "-X main.version=v0.20.3"},
				{"-buildvcs=false", "-ldflags", "-X main.srcDir=/the/checkout -X main.version=v0.19.0-27-gabcdef1"},
			} {
				if err := c.build(dir, smallEnv, args...); err != nil {
					return err
				}
			}
			return nil
		}}
}

const oldDunSrc = `package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

var (
	version = "v0.0.0"
	srcDir  = ""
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

func acp() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage ` + "`json:\"id\"`" + `
			Method string          ` + "`json:\"method\"`" + `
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
`
