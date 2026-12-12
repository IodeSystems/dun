package main

import (
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// title_for_user is on unless something says off: the env over the
// provider's over the config's.
func TestNoTitleForUser(t *testing.T) {
	var fc dunconfig.DunConfig
	if err := json.Unmarshal([]byte(`{"provider":"local","title_for_user":false,"providers":[
		{"name":"local","url":"http://127.0.0.1:2/v1","title_for_user":true},
		{"name":"odd","url":"https://odd.example/v1","title_for_user":false},
		{"name":"api","url":"https://api.example/v1"}]}`), &fc); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fc       dunconfig.DunConfig
		url, env string
		off      bool
	}{
		{dunconfig.DunConfig{}, "https://x/v1", "", false},
		{fc, "http://127.0.0.1:2/v1/", "", false},
		{fc, "https://odd.example/v1", "", true},
		{fc, "https://api.example/v1", "", true}, // the config's
		{fc, "https://api.example/v1", "1", false},
		{dunconfig.DunConfig{}, "https://x/v1", "0", true},
		{dunconfig.DunConfig{}, "https://x/v1", "off", true},
	} {
		if got := noTitleForUser(c.fc, c.url, c.env); got != c.off {
			t.Errorf("%s env %q: off %v, want %v", c.url, c.env, got, c.off)
		}
	}
}
