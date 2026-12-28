package proto

import (
	"encoding/json"
	"os"
	"testing"
)

// addressVectors is testdata/address.json, which the desk's parser
// (desk/src/address.ts) is tested against too.
type addressVectors struct {
	Vectors []struct {
		In   string `json:"in"`
		Want struct {
			Kind      string `json:"kind"`
			ID        string `json:"id"`
			Step      string `json:"step"`
			Host      string `json:"host"`
			Depth     int    `json:"depth"`
			DepsDepth int    `json:"depsDepth"`
		} `json:"want"`
		String string `json:"string"`
		Err    bool   `json:"err"`
	} `json:"vectors"`
}

func TestParseAddressVectors(t *testing.T) {
	b, err := os.ReadFile("testdata/address.json")
	if err != nil {
		t.Fatal(err)
	}
	var v addressVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, c := range v.Vectors {
		got, err := ParseAddress(c.In)
		if c.Err {
			if err == nil {
				t.Errorf("ParseAddress(%q) = %+v, want an error", c.In, got)
			}
			continue
		}
		w := c.Want
		want := Address{Kind: w.Kind, ID: w.ID, Step: w.Step, Host: w.Host, Depth: w.Depth, DepsDepth: w.DepsDepth}
		if err != nil || got != want {
			t.Errorf("ParseAddress(%q) = %+v, %v; want %+v", c.In, got, err, want)
			continue
		}
		if s := got.String(); s != c.String {
			t.Errorf("ParseAddress(%q).String() = %q, want %q", c.In, s, c.String)
		}
		if again, err := ParseAddress(got.String()); err != nil || again != got {
			t.Errorf("ParseAddress(%q) again = %+v, %v; want %+v", got.String(), again, err, got)
		}
	}
}

func TestAddressHelpers(t *testing.T) {
	if s := ChildSession("3", 5); s != "3.5" {
		t.Errorf("ChildSession = %q", s)
	}
	if s := StepAddress("20261217-150405", "3"); s != "20261217-150405#3" {
		t.Errorf("StepAddress = %q", s)
	}
	// A need's plan: dund's a session id, the gateway's <agent>:<sid>.
	for in, want := range map[string]string{"dun#S#1@hz?depth=1": "S", "fake:s1#1": "fake:s1", "dun:S#2": "S"} {
		a, err := ParseAddress(in)
		if err != nil || a.PlanID() != want {
			t.Errorf("ParseAddress(%q).PlanID() = %q, %v; want %q", in, a.PlanID(), err, want)
		}
		if again, _ := ParseAddress(StepAddress(a.PlanID(), a.Step)); again.PlanID() != want {
			t.Errorf("StepAddress(%q, %q) reads back as plan %q", a.PlanID(), a.Step, again.PlanID())
		}
	}
}
