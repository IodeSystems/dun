package acpgw

import (
	"net/http/httptest"
	"testing"
)

func TestViaHTTPS(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		h, v string
		want bool
	}{
		{"", "", false},
		{"X-Forwarded-Proto", "https", true},
		{"X-Forwarded-Proto", "HTTPS, http", true},
		{"X-Forwarded-Proto", "http", false},
		{"Forwarded", `for=10.0.0.1;proto=https;host=x`, true},
		{"Forwarded", `proto="https", proto=http`, true},
		{"Forwarded", `proto=http, proto=https`, false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if c.h != "" {
			r.Header.Set(c.h, c.v)
		}
		if got := viaHTTPS(r); got != c.want {
			t.Errorf("%s: %q = %v, want %v", c.h, c.v, got, c.want)
		}
	}
}
