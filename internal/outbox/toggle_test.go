package outbox

import "testing"

// The toggle's default: the config key when set; else off (a new install).
func TestDefault(t *testing.T) {
	yes, no := true, false
	if Default(nil) {
		t.Fatal("a new install's outbox is off")
	}
	if !Default(&yes) || Default(&no) {
		t.Fatal("the config key decides")
	}
}

func TestParse(t *testing.T) {
	for v, want := range map[string]bool{"on": true, " ON ": true, "true": true, "1": true, "off": false, "no": false} {
		if got, ok := Parse(v); !ok || got != want {
			t.Errorf("%q: %v %v", v, got, ok)
		}
	}
	if _, ok := Parse("maybe"); ok {
		t.Error("maybe is neither")
	}
	if Word(true) != "on" || Word(false) != "off" {
		t.Error("Word")
	}
}
