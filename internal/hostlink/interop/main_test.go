package main

import (
	"context"
	"testing"
)

// The interop relay's resolver says every domain takes mail, so a desk
// test's made-up address passes the relay's check (internal/relay.Resolver).
func TestAnyDomainTakesMail(t *testing.T) {
	var d anyDomain
	mx, err := d.LookupMX(context.Background(), "example.test")
	if err != nil || len(mx) == 0 {
		t.Fatalf("LookupMX: %v %v", mx, err)
	}
	if hs, err := d.LookupHost(context.Background(), "example.test"); err != nil || len(hs) == 0 {
		t.Fatalf("LookupHost: %v %v", hs, err)
	}
}
