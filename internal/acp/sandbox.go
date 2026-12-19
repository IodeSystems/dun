package acp

import (
	"encoding/json"
	"slices"
	"strings"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/internal/workstyle"
	"github.com/iodesystems/dun/proto"
)

// The session's sandbox (docs/dun-acp.md "Sandboxes"; harness/sandbox.go):
// the sandbox option, and the sandbox a session/new asks for in
// _meta.dun.sandbox, which becomes its engine's --sandbox. The bridge
// checks only that it is a sandbox: the minimum and the person's
// confirmation of a loosening are the gateway's (dun-acp), which holds the
// system's settings. _meta.dun.profile naming a sandbox is read too
// (deprecated: its key before 2026-12-17; "profile" is the work-style
// profile now, profilemeta.go).

const optSandbox = "sandbox"

// optSandboxOld is the option's id before 2026-12-17, still taken by
// session/set_config_option. Deprecated: set "sandbox".
const optSandboxOld = "profile"

// sandboxCategory is the option's category: dun's own (ACP's are model,
// mode and thought_level).
const sandboxCategory = "_sandbox"

// sandboxStamp is the settings event's sandbox as a stamp (None for none).
func sandboxStamp(b *proto.SandboxStamp) sandbox.Stamp {
	if b == nil {
		return sandbox.None
	}
	return sandbox.Stamp{Name: b.Name, Revision: b.Revision, Hash: b.Hash}
}

// sandboxValue is a stamp as the option's value: its name in this
// release's revision, name@revision in another, none for none.
func sandboxValue(s sandbox.Stamp) string {
	if sandbox.IsNone(s) {
		return sandbox.NoneName
	}
	if s.Revision != isolation.ProfileRevision {
		return sandbox.Ref(s)
	}
	return s.Name
}

// sandboxOption is the sandbox select, once the engine has said its
// settings: none and agentkit's sandboxes, weakest first; the current one
// with its stamp in _meta.dun.box.
func (c config) sandboxOption() (*sdk.SessionConfigOption, []string) {
	if c.settings == nil {
		return nil, nil
	}
	cur := sandboxStamp(c.settings.Box)
	values := []string{sandbox.NoneName}
	opts := sdk.SessionConfigSelectOptionsUngrouped{{Value: sandbox.NoneName, Name: "none",
		Description: sdk.Ptr("no sandbox")}}
	for _, s := range sandbox.All() {
		values = append(values, s.Name)
		opts = append(opts, sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(s.Name), Name: s.Name,
			Description: sdk.Ptr("agentkit's " + s.String())})
	}
	v := sandboxValue(cur)
	if !slices.Contains(values, v) {
		values = append(values, v)
		opts = append(opts, sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(v), Name: v, Description: sdk.Ptr("agentkit's " + cur.String())})
	}
	meta := sdk.Meta{}
	if !sandbox.IsNone(cur) {
		b, _ := json.Marshal(map[string]any{"box": cur})
		meta["dun"] = b
	}
	o := &sdk.SessionConfigOption{Select: &sdk.SessionConfigOptionSelect{
		Id: optSandbox, Name: "Sandbox", Category: sdk.Ptr(sdk.SessionConfigOptionCategory(sandboxCategory)),
		Description: sdk.Ptr("The session's sandbox, one of agentkit's: its sub-agents run at it or stricter. " +
			"Tightening goes at once; a looser one needs the person's confirmation (passkey or code) on a gateway that holds a minimum."),
		CurrentValue: sdk.SessionConfigValueId(v), Options: sdk.SessionConfigSelectOptions{Ungrouped: &opts},
	}}
	if len(meta) > 0 {
		o.Select.Meta = meta
	}
	return o, values
}

// dunMetaOf is a request's _meta.dun: its sandbox and its work-style
// profile. A "profile" that names a sandbox (one of agentkit's, or none)
// is the sandbox: its key before 2026-12-17.
func dunMetaOf(m sdk.Meta) (sandboxRef, profile string) {
	raw, ok := m["dun"]
	if !ok {
		return "", ""
	}
	var v struct {
		Sandbox string `json:"sandbox"`
		Profile string `json:"profile"`
	}
	_ = json.Unmarshal(raw, &v)
	if v.Sandbox == "" && (sandbox.IsRef(v.Profile) || strings.EqualFold(strings.TrimSpace(v.Profile), sandbox.NoneName)) {
		return v.Profile, ""
	}
	return v.Sandbox, v.Profile
}

// sandboxArgs is the engine flags for a session/new's _meta.dun: --sandbox
// <ref> for its sandbox, --profile <name> for its work-style profile
// (internal/workstyle; fixed for the session), --outbox=on|off for its
// outbox (internal/outbox) and --no-exec for exec false. A name that is no sandbox,
// or no profile, is refused; neither given is no flags.
func sandboxArgs(m sdk.Meta) ([]string, error) {
	p, prof := dunMetaOf(m)
	var out []string
	if p != "" {
		if _, err := sandbox.Lookup(p); err != nil {
			return nil, sdk.NewInvalidParams(map[string]any{"error": err.Error(), "sandbox": p})
		}
		out = append(out, "--sandbox", p)
	}
	if strings.TrimSpace(prof) != "" {
		n, err := workstyle.Named(prof)
		if err != nil {
			return nil, sdk.NewInvalidParams(map[string]any{"error": err.Error(), "profile": prof})
		}
		out = append(out, "--profile", n)
	}
	if on, ok := dunOutboxOf(m); ok {
		out = append(out, "--outbox="+outbox.Word(on)) // fixed for the session (harness/outbox.go)
	}
	if dunExecOff(m) {
		out = append(out, "--no-exec") // no exec tool (harness Config.NoExec)
	}
	return out, nil
}

// dunExecOff is a request's _meta.dun.exec false: the session runs no
// command (the gateway's session review). true or none is exec as ever.
func dunExecOff(m sdk.Meta) bool {
	raw, has := m["dun"]
	if !has {
		return false
	}
	var v struct {
		Exec *bool `json:"exec"`
	}
	return json.Unmarshal(raw, &v) == nil && v.Exec != nil && !*v.Exec
}

// dunOutboxOf is a request's _meta.dun.outbox: the outbox on or off for
// the session (a bool, or "on"/"off"); ok false when it names none.
func dunOutboxOf(m sdk.Meta) (on, ok bool) {
	raw, has := m["dun"]
	if !has {
		return false, false
	}
	var v struct {
		Outbox json.RawMessage `json:"outbox"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Outbox) == 0 || string(v.Outbox) == "null" {
		return false, false
	}
	var b bool
	if json.Unmarshal(v.Outbox, &b) == nil {
		return b, true
	}
	var w string
	if json.Unmarshal(v.Outbox, &w) == nil {
		return outbox.Parse(w)
	}
	return false, false
}
