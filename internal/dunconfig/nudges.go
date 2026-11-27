package dunconfig

import (
	"bytes"
	"encoding/json"
	"sort"
)

// NudgeSetting is one entry of config.json's "nudges" (docs/nudges.md): on
// turns the nudge on or off, every other key is a knob's value. The file is
// flat, as a person writes it:
//
//	"nudges": {"plan-rounds": {"on": false}, "recap-large": {"chars": 30000}}
//
// A bool knob value (notify: true) is stored as 1, false as 0. A value
// that is neither is kept in Bad, not an error: an error here would make
// the whole config.json unreadable (LoadConfigFile), providers and all.
type NudgeSetting struct {
	On    *bool          // nil: not set
	Knobs map[string]int // knob name → value
	Bad   []string       // keys whose value was not read, sorted
}

// UnmarshalJSON reads the flat form.
func (s *NudgeSetting) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	*s = NudgeSetting{}
	if err := json.Unmarshal(b, &raw); err != nil {
		s.Bad = []string{"(not an object)"}
		return nil
	}
	for k, v := range raw {
		v = bytes.TrimSpace(v)
		if k == "on" {
			var on bool
			if err := json.Unmarshal(v, &on); err != nil {
				s.Bad = append(s.Bad, k)
				continue
			}
			s.On = &on
			continue
		}
		var n int
		switch string(v) {
		case "true":
			n = 1
		case "false":
			n = 0
		default:
			if err := json.Unmarshal(v, &n); err != nil {
				s.Bad = append(s.Bad, k)
				continue
			}
		}
		if s.Knobs == nil {
			s.Knobs = map[string]int{}
		}
		s.Knobs[k] = n
	}
	sort.Strings(s.Bad)
	return nil
}

// MarshalJSON writes the flat form, keys sorted.
func (s NudgeSetting) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	if s.On != nil {
		m["on"] = *s.On
	}
	keys := make([]string, 0, len(s.Knobs))
	for k := range s.Knobs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m[k] = s.Knobs[k]
	}
	return json.Marshal(m)
}
