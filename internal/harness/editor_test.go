package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

func fakeOffer() proto.EditorOffer {
	return proto.EditorOffer{Client: "IntelliJ IDEA 2026.3", Cwd: "/work/app", ReadText: true, WriteText: true, Terminal: true,
		Other: []string{"elicitation.form", "air:planFile"},
		Servers: []proto.EditorServer{
			{Name: "idea", Transport: "stdio", Command: "/opt/idea/bin/mcp", Args: []string{"--stdio"},
				Env: []proto.NamedVal{{Name: "IJ_TOKEN", Value: "s3cret-env"}}},
			{Name: "web", Transport: "http", URL: "http://127.0.0.1:64342/mcp",
				Headers: []proto.NamedVal{{Name: "Authorization", Value: "Bearer s3cret-hdr"}}},
		}}
}

// /acp names each offer, and the env and header names, never a value.
func TestEditorView(t *testing.T) {
	h := &Harness{}
	if v := h.EditorView(); !strings.Contains(v, "no editor offer") {
		t.Errorf("no offer: %q", v)
	}
	line := h.SetEditorOffer(fakeOffer())
	v := h.EditorView()
	for _, want := range []string{"IntelliJ IDEA 2026.3", "/work/app", "fs read", "terminal", "air:planFile",
		"idea · stdio: /opt/idea/bin/mcp --stdio · env IJ_TOKEN", "web · http: http://127.0.0.1:64342/mcp · headers Authorization"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	for _, s := range []string{v, line} {
		if strings.Contains(s, "s3cret") {
			t.Errorf("a secret value is shown:\n%s", s)
		}
	}
}
