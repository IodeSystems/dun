package dunconfig

import (
	"os"
	"reflect"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	c := DunConfig{URL: "http://x:9", Model: "my-model", Key: "sk-abcd1234"}
	if err := SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(); !reflect.DeepEqual(got, c) {
		t.Fatalf("round-trip mismatch: %+v != %+v", got, c)
	}
	// The key is secret → 0600.
	st, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("config perms = %v, want 0600", perm)
	}
}

func TestLoadConfig_missingIsZero(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if got := LoadConfig(); !reflect.DeepEqual(got, DunConfig{}) {
		t.Fatalf("missing config should be zero, got %+v", got)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := FirstNonEmpty("", "", "c"); got != "c" {
		t.Fatalf("got %q", got)
	}
	if got := FirstNonEmpty("a", "b"); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := FirstNonEmpty("", ""); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMaskKey(t *testing.T) {
	cases := map[string]string{"": "(none)", "abcd": "****", "sk-abcd1234": "****1234"}
	for in, want := range cases {
		if got := MaskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// account_zdr saves the host's word that a provider's account keeps no
// data; a login again to it keeps it.
func TestAccountZDROp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "oa", URL: "https://api.openai.com/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "account_zdr", Name: "oa", AccountZDR: true}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("oa"); !p.AccountZDR {
		t.Fatalf("not saved: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "oa", URL: "https://api.openai.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("oa"); !p.AccountZDR || p.Key != "k" {
		t.Fatalf("a login again lost it: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "account_zdr", Name: "oa"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("oa"); p.AccountZDR {
		t.Fatal("not turned off")
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "account_zdr", Name: "nope", AccountZDR: true}); err == nil {
		t.Fatal("a provider not logged in")
	}
}

// gateway names a provider a gateway that takes the ZDR fields; a login
// again keeps it.
func TestGatewayOp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "gw", URL: "https://gw.example.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "provider-fields"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "gw", URL: "https://gw.example.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("gw"); p.Gateway != GatewayProviderFields {
		t.Fatalf("not kept: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "none"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("gw"); p.Gateway != "" {
		t.Fatal("not turned off")
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "litellm"}); err == nil {
		t.Fatal("a gateway that is none of them was taken")
	}
}
