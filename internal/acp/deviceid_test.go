package acp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

func newSessionAs(r *rig, dev string) (sdk.NewSessionResponse, error) {
	raw, _ := json.Marshal(map[string]string{"id": dev})
	return r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}, Meta: sdk.Meta{"dun": raw}})
}

func reqCode(err error) int {
	var re *sdk.RequestError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

// A session/new's _meta.dun.id, made on the device, is dund's create's ID.
func TestNewSessionPassesTheDevicesID(t *testing.T) {
	r := newRig(t)
	dev := proto.NewDeviceSessionID(time.Now())
	if _, err := newSessionAs(r, dev); err != nil {
		t.Fatal(err)
	}
	if cr := <-r.d.creates; cr.ID != dev || cr.Resume != "" {
		t.Fatalf("create %+v: want ID %s", cr, dev)
	}
}

// dund's refusal of a taken id is the bridge's -32053, for the client to
// load the session instead; a malformed id never reaches dund.
func TestNewSessionRefusesATakenOrMalformedID(t *testing.T) {
	r := newRig(t)
	r.d.set(func(f *fakeDund) { f.createErr = proto.ErrSessionTaken })
	if _, err := newSessionAs(r, proto.NewDeviceSessionID(time.Now())); reqCode(err) != codeSessionTaken {
		t.Fatalf("a taken id: %v", err)
	}
	<-r.d.creates
	if _, err := newSessionAs(r, "20261223-101502-2"); reqCode(err) != -32602 {
		t.Fatalf("a malformed id: %v", err)
	}
	select {
	case cr := <-r.d.creates:
		t.Fatalf("a malformed id reached dund: %+v", cr)
	default:
	}
}
