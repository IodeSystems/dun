package main

import (
	"strings"

	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/proto"
)

// engineBox is the session's isolation profile (harness/boxprofile.go),
// for the settings event. Set once at start.
var engineBox isoprofile.Stamp

// boxRef is --profile's value when it names an isolation profile (one of
// agentkit's, or none), "" when it is the tool profile's (default, lean)
// or unset.
func boxRef(v string) string {
	if isoprofile.IsRef(v) || strings.EqualFold(strings.TrimSpace(v), isoprofile.NoneName) {
		return strings.TrimSpace(v)
	}
	return ""
}

// boxEvent is engineBox for the settings event: nil for none.
func boxEvent() *proto.BoxProfile {
	if isoprofile.IsNone(engineBox) {
		return nil
	}
	return &proto.BoxProfile{Name: engineBox.Name, Revision: engineBox.Revision, Hash: engineBox.Hash}
}
