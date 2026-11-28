package ts

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// The header names the protocol's tools hash, computed here from the raw
// tools/list and not through schema; each call sends its tool's own hash.
func TestHashesAreTheProtocols(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/tools/everything.json")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name         string          `json:"name"`
			Description  string          `json:"description"`
			InputSchema  json.RawMessage `json:"inputSchema"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	var ins []protocol.HashInput
	for _, tl := range list.Tools {
		ins = append(ins, protocol.HashInput{Name: tl.Name, Description: tl.Description, InputSchema: tl.InputSchema, OutputSchema: tl.OutputSchema})
	}
	want, err := protocol.ToolsHash(ins)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := schema.ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := string(Emit("everything", docs, "g")[0].Content)
	if !strings.Contains(strings.SplitN(out, "\n", 2)[0], "tools-hash "+want+" ") {
		t.Errorf("header %q, want tools hash %s", strings.SplitN(out, "\n", 2)[0], want)
	}
	for _, h := range ins {
		th, _ := protocol.ToolHash(h)
		if !strings.Contains(out, "callTool(SERVER, \""+h.Name+"\", args, \""+th+"\", { typed: ") {
			t.Errorf("%s: no call with its hash %s", h.Name, th)
		}
	}
}
