package acp

import (
	"context"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
)

// initialize advertises the agent's MCP capability: mcpCapabilities.http is
// set, because dun connects the Streamable HTTP servers the editor offers,
// and sse is not, because sse servers are shown but never connected
// (internal/harness/editorSupported). The rig serves the agent over pipes
// to the SDK client, so what the test reads is what a client on the wire
// sees — the positive (http) and the absence (sse) in one composition test.
func TestMcpCapabilitiesAdvertised(t *testing.T) {
	r := newRig(t)
	res, err := r.cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber})
	if err != nil {
		t.Fatal(err)
	}
	caps := res.AgentCapabilities.McpCapabilities
	if !caps.Http {
		t.Errorf("mcpCapabilities.http is not advertised: %+v", caps)
	}
	if caps.Sse {
		t.Errorf("mcpCapabilities.sse is advertised, but sse servers are never connected: %+v", caps)
	}
}
