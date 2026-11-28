package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// The envelope's own codes are mcpx's, and its version is mcpx's.
func TestCodesAreTheProtocols(t *testing.T) {
	for _, c := range []string{CodeBadRequest, CodeNotAllowed, CodeTimeout, CodeTooLarge, CodeInternal} {
		found := false
		for _, p := range protocol.Codes {
			found = found || p == c
		}
		if !found {
			t.Errorf("%q is not a protocol code", c)
		}
	}
	if ProtocolVersion != protocol.Version {
		t.Errorf("ctl v%d, protocol v%d", ProtocolVersion, protocol.Version)
	}
}

// A ctl reply reads as a protocol reply, and back, field for field.
func TestReplyIsTheProtocols(t *testing.T) {
	rep := Reply{V: 1, ID: 3, Error: &Error{Message: "log in", Code: "needs_login", Data: json.RawMessage(`{"login":"dun mcp login jira","server":"jira"}`)}}
	b, _ := json.Marshal(rep)
	var p protocol.Reply
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.V != 1 || p.ID != 3 || p.Error.Code != "needs_login" || string(p.Error.Data) != string(rep.Error.Data) {
		t.Fatalf("%s -> %+v", b, p.Error)
	}
	b2, _ := json.Marshal(p)
	if string(b) != string(b2) {
		t.Errorf("ctl %s\nprotocol %s", b, b2)
	}
	if a, z := reflect.TypeOf(Request{}).NumField(), reflect.TypeOf(protocol.Request{}).NumField(); a != z {
		t.Errorf("Request fields: ctl %d, protocol %d", a, z)
	}
}

func TestErrorCodes(t *testing.T) {
	s, tok := testServer(t)
	s.Handle("login", func(context.Context, Caller, json.RawMessage) (any, error) {
		return nil, fmt.Errorf("wrapped: %w", &Error{Message: "jira needs a login", Code: "needs_login", Data: json.RawMessage(`{"server":"jira","login":"dun mcp login jira"}`)})
	})
	s.Handle("plain", func(context.Context, Caller, json.RawMessage) (any, error) { return nil, errors.New("no") })
	s.Handle("bad", func(context.Context, Caller, json.RawMessage) (any, error) { return func() {}, nil })
	s.HandleWith("slow", MethodOpts{Default: 20 * time.Millisecond}, func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	ctx := context.Background()
	for _, c := range []struct {
		req  Request
		code string
	}{
		{Request{Method: "login", Token: tok}, "needs_login"},
		{Request{Method: "plain", Token: tok}, ""},
		{Request{Method: "bad", Token: tok}, CodeInternal},
		{Request{Method: "slow", Token: tok}, CodeTimeout},
		{Request{Method: "nope", Token: tok}, CodeBadRequest},
		{Request{Method: "plain", Token: "x"}, CodeNotAllowed},
		{Request{Method: "plain", Token: tok, Session: "other"}, CodeNotAllowed},
	} {
		rep, err := Call(ctx, s.Path(), c.req)
		if err != nil || rep.Error == nil || rep.Error.Code != c.code {
			t.Errorf("%s: %v %+v", c.req.Method, err, rep.Error)
		}
	}
	rep, _ := Call(ctx, s.Path(), Request{Method: "login", Token: tok})
	var d protocol.LoginData
	if json.Unmarshal(rep.Error.Data, &d) != nil || d.Login != "dun mcp login jira" || rep.Error.Message != "jira needs a login" {
		t.Errorf("%+v", rep.Error)
	}
}

// SetAuth names tokens Allow did not, each request; SetPeerCheck refuses a
// connection before its request.
func TestAuthAndPeerCheck(t *testing.T) {
	s, tok := testServer(t)
	live := true
	s.SetAuth(func(tk string) (Caller, bool) { return Caller{Role: RoleOwner}, tk == "named" && live })
	ctx := context.Background()
	rep, err := Call(ctx, s.Path(), Request{Method: "echo", Token: "named"})
	if err != nil || rep.Error != nil || !strings.HasPrefix(string(rep.Result), `{"text":"owner`) {
		t.Fatalf("%v %+v %s", err, rep.Error, rep.Result)
	}
	live = false
	if rep, _ := Call(ctx, s.Path(), Request{Method: "echo", Token: "named"}); rep.Error == nil || rep.Error.Code != CodeNotAllowed {
		t.Errorf("revoked: %+v", rep.Error)
	}
	if rep, _ := Call(ctx, s.Path(), Request{Method: "echo", Token: tok}); rep.Error != nil {
		t.Errorf("allowed token: %+v", rep.Error)
	}
	s.SetPeerCheck(func(net.Conn) error { return errors.New("peer 1001 is not dund's user") })
	rep, err = Call(ctx, s.Path(), Request{Method: "echo", Token: tok})
	if err != nil || rep.Error == nil || rep.Error.Code != CodeNotAllowed || !strings.Contains(rep.Error.Message, "1001") {
		t.Errorf("peer: %v %+v", err, rep.Error)
	}
}
