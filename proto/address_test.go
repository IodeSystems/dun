package proto

import "testing"

func TestParseAddress(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Address
		ok   bool
	}{
		{"dun#3.5@hz", Address{Session: "3.5", Host: "hz"}, true},
		{"3.5", Address{Session: "3.5"}, true},
		{"20261217-010203", Address{Session: "20261217-010203"}, true},
		{"20261217-010203.2@hz", Address{Session: "20261217-010203.2", Host: "hz"}, true},
		{"claude#abc", Address{Agent: "claude", Session: "abc"}, true},
		{"20261217-010203#2", Address{Session: "20261217-010203.2"}, true}, // the old alias
		{"dun#20261217-010203#2", Address{Session: "20261217-010203#2"}, true},
		{"", Address{}, false},
		{"dun#", Address{}, false},
	} {
		got, ok := ParseAddress(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseAddress(%q) = %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if s := (Address{Session: "3.5", Host: "hz"}).String(); s != "3.5@hz" {
		t.Errorf("String = %q", s)
	}
	if s := ChildSession("3", 5); s != "3.5" {
		t.Errorf("ChildSession = %q", s)
	}
}
