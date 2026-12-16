package acp

import (
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"
)

// A model approval (harness/modelgate.go) without forms is a permission
// with a kind per answer, the primary on the right: Deny, Allow for this
// session, Allow once; each sends its answer's words.
func TestPermission_ModelApproval(t *testing.T) {
	opts, _ := modelperm.Options()
	a := &proto.Ask{AskID: "a1", Question: "The main agent wants a sub-agent on big …", Options: opts}
	r := permissionRequest("s1", a)
	want := []struct {
		name   string
		kind   sdk.PermissionOptionKind
		answer modelperm.Answer
	}{
		{modelperm.Deny, sdk.PermissionOptionKindRejectOnce, modelperm.Denied},
		{modelperm.AllowSession, sdk.PermissionOptionKindAllowAlways, modelperm.Session},
		{modelperm.AllowOnce, sdk.PermissionOptionKindAllowOnce, modelperm.Once},
	}
	if len(r.Options) != len(want) {
		t.Fatalf("options %+v", r.Options)
	}
	for i, w := range want {
		o := r.Options[i]
		v, ok := permAnswer(a, o.OptionId)
		got, _ := modelperm.Parse(v)
		if o.Name != w.name || o.Kind != w.kind || !ok || got != w.answer {
			t.Errorf("option %d: %+v answers %q", i, o, v)
		}
	}
}
