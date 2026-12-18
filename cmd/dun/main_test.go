package main

import (
	"os"
	"testing"

	"github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/update/updatetest"
)

// TestMain keeps every test off the real $DUN_HOME: a test that makes a
// worktree registers its temp repo as a project, and that must land in a temp
// home, not in ~/.dun/projects.json.
func TestMain(m *testing.M) {
	isolation.MaybeServeBoxAgent() // a sandboxed shell's box agent: this binary
	if os.Getenv(fakeMCPEnv) != "" {
		fakeStdioMCP() // a fake MCP server (mcpcli_test.go), not a test run
		return
	}
	if os.Getenv(asNextProtoEnv) != "" {
		asNextProto() // this tree's dun a protocol version on (acp_crossbuild_test.go), not a test run
		return
	}
	updatetest.UseFakeBuilds() // toolver_test.go's go-installed tool stand-ins
	home, err := os.MkdirTemp("", "dun-cmd-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("DUN_HOME", home)
	// And off the real home directory: a harness reads the user's rules
	// files (~/AGENTS.md, ~/CLAUDE.md, ~/.claude/CLAUDE.md, dun/rules.go).
	os.Setenv("HOME", home)
	// Off the user's shared tool daemons, as the dun package's TestMain:
	// a real poly-lsp-mcp would proxy to ~/.poly-lsp's, raglit read ~/.raglit.
	os.Setenv("POLY_LSP_NO_DAEMON", "1")
	os.Setenv("POLY_LSP_HOME", home+"/poly-lsp")
	os.Setenv("XDG_RUNTIME_DIR", home)
	os.Setenv("RAGLIT_ROOT", home+"/rag")
	os.Setenv("DUN_REGISTRY", "off") // never the network
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
