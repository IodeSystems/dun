package acp

import (
	"encoding/json"
	"slices"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/agentkit/isolation"

	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/proto"
)

// The session's isolation profile (docs/dun-acp.md "Isolation profiles";
// harness/boxprofile.go): the profile option, and the profile a
// session/new asks for in _meta.dun.profile, which becomes its engine's
// --profile. The bridge checks only that it is a profile: the minimum and
// the person's confirmation of a loosening are the gateway's (dun-acp),
// which holds the system's settings.

const optProfile = "profile"

// profileCategory is the option's category: dun's own (ACP's are model,
// mode and thought_level).
const profileCategory = "_profile"

// boxStamp is the settings event's profile as a stamp (None for none).
func boxStamp(b *proto.BoxProfile) isoprofile.Stamp {
	if b == nil {
		return isoprofile.None
	}
	return isoprofile.Stamp{Name: b.Name, Revision: b.Revision, Hash: b.Hash}
}

// profileValue is a stamp as the option's value: its name in this
// release's revision, name@revision in another, none for none.
func profileValue(s isoprofile.Stamp) string {
	if isoprofile.IsNone(s) {
		return isoprofile.NoneName
	}
	if s.Revision != isolation.ProfileRevision {
		return isoprofile.Ref(s)
	}
	return s.Name
}

// profileOption is the profile select, once the engine has said its
// settings: none and agentkit's profiles, weakest first; the current one
// with its stamp in _meta.dun.box.
func (c config) profileOption() (*sdk.SessionConfigOption, []string) {
	if c.settings == nil {
		return nil, nil
	}
	cur := boxStamp(c.settings.Box)
	values := []string{isoprofile.NoneName}
	opts := sdk.SessionConfigSelectOptionsUngrouped{{Value: isoprofile.NoneName, Name: "none",
		Description: sdk.Ptr("no isolation profile")}}
	for _, s := range isoprofile.Profiles() {
		values = append(values, s.Name)
		opts = append(opts, sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(s.Name), Name: s.Name,
			Description: sdk.Ptr("agentkit's " + s.String())})
	}
	v := profileValue(cur)
	if !slices.Contains(values, v) {
		values = append(values, v)
		opts = append(opts, sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(v), Name: v, Description: sdk.Ptr("agentkit's " + cur.String())})
	}
	meta := sdk.Meta{}
	if !isoprofile.IsNone(cur) {
		b, _ := json.Marshal(map[string]any{"box": cur})
		meta["dun"] = b
	}
	o := &sdk.SessionConfigOption{Select: &sdk.SessionConfigOptionSelect{
		Id: optProfile, Name: "Isolation profile", Category: sdk.Ptr(sdk.SessionConfigOptionCategory(profileCategory)),
		Description: sdk.Ptr("The session's isolation profile, one of agentkit's: its sub-agents run at it or stricter. " +
			"Tightening goes at once; a looser one needs the person's confirmation (passkey or code) on a gateway that holds a minimum."),
		CurrentValue: sdk.SessionConfigValueId(v), Options: sdk.SessionConfigSelectOptions{Ungrouped: &opts},
	}}
	if len(meta) > 0 {
		o.Select.Meta = meta
	}
	return o, values
}

// profileMeta is a request's _meta.dun.profile ("" when it names none).
func profileMeta(m sdk.Meta) string {
	raw, ok := m["dun"]
	if !ok {
		return ""
	}
	var v struct {
		Profile string `json:"profile"`
	}
	_ = json.Unmarshal(raw, &v)
	return v.Profile
}

// profileArgs is the engine flags for a session/new's _meta.dun.profile:
// --profile <ref>, none when it names none. A name that is no profile is
// refused.
func profileArgs(m sdk.Meta) ([]string, error) {
	p := profileMeta(m)
	if p == "" {
		return nil, nil
	}
	if _, err := isoprofile.Lookup(p); err != nil {
		return nil, sdk.NewInvalidParams(map[string]any{"error": err.Error(), "profile": p})
	}
	return []string{"--profile", p}, nil
}
