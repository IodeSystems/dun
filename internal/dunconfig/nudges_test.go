package dunconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNudgeSetting_FlatForm(t *testing.T) {
	var c DunConfig
	err := json.Unmarshal([]byte(`{"model":"m","nudges":{"plan-rounds":{"on":false,"rounds":30},"effort-step-up":{"notify":true}}}`), &c)
	if err != nil {
		t.Fatal(err)
	}
	pr := c.Nudges["plan-rounds"]
	if pr.On == nil || *pr.On || pr.Knobs["rounds"] != 30 {
		t.Fatalf("plan-rounds = %+v", pr)
	}
	if c.Nudges["effort-step-up"].Knobs["notify"] != 1 {
		t.Fatalf("a bool knob is 1: %+v", c.Nudges["effort-step-up"])
	}
	b, _ := json.Marshal(pr)
	if string(b) != `{"on":false,"rounds":30}` {
		t.Fatalf("marshal = %s", b)
	}
}

// A bad value is kept aside, not an error: the rest of config.json (the
// providers) still loads.
func TestNudgeSetting_BadValueKeepsConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"model":"m","nudges":{"plan-rounds":{"on":"no","rounds":"x","fails":2},"cd-nudge":7}}`), 0o600)
	c := LoadConfigFile(p)
	if c.Model != "m" {
		t.Fatalf("config not read: %+v", c)
	}
	pr := c.Nudges["plan-rounds"]
	if !slices.Equal(pr.Bad, []string{"on", "rounds"}) || pr.Knobs["fails"] != 2 || pr.On != nil {
		t.Fatalf("plan-rounds = %+v", pr)
	}
	if len(c.Nudges["cd-nudge"].Bad) != 1 {
		t.Fatalf("cd-nudge = %+v", c.Nudges["cd-nudge"])
	}
}
