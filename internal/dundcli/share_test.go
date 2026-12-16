package dundcli

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hostshare"
)

// keys is a device's or a host's pair of keys.
func keys(t *testing.T) (ed25519.PrivateKey, []byte) {
	t.Helper()
	_, s, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dh, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return s, dh.PublicKey().Bytes()
}

// TestSystemOffersFoldTheGatewaysLog: dund takes the offers from the log
// the gateway keeps (system-log.json): none there is no system; an
// approved offer is in the fold, with its owner in the subject; an
// approved withdrawal takes it out.
func TestSystemOffersFoldTheGatewaysLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), acpsys.LogFile)
	read := systemOffers(path)
	if offers, in, err := read(); err != nil || in || len(offers) != 0 {
		t.Fatalf("no log: %v %v %v", offers, in, err)
	}

	dev, devDH := keys(t)
	host, hostDH := keys(t)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	create := acpsys.Change{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: dev.Public().(ed25519.PublicKey), DH: devDH, Name: "phone", SysName: "Personal", At: 1}
	create.Sign(dev)
	l, err := acpsys.NewLog(create)
	if err != nil {
		t.Fatal(err)
	}
	at := int64(1)
	do := func(c acpsys.Change) {
		t.Helper()
		c = l.Prepare(c)
		at++
		c.At = at
		c.Sign(dev)
		c.Approve(host, acpsys.ApproveTOTP, nil)
		if err := l.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	save := func() {
		t.Helper()
		b, _ := json.Marshal(l.Copy())
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	do(acpsys.Change{Op: acpsys.OpAdd, Kind: acpsys.KindHost, Key: host.Public().(ed25519.PublicKey), DH: hostDH, Name: "desktop"})
	save()
	if offers, in, err := read(); err != nil || !in || len(offers) != 0 {
		t.Fatalf("a system, nothing offered: %v %v %v", offers, in, err)
	}

	o := hostshare.Offer{Kind: hostshare.KindMCP, Name: "github", Hosts: []string{"hz"}}
	do(acpsys.Change{Op: acpsys.OpOffer, Subject: o.Subject("desktop"), Value: o.Value()})
	save()
	offers, in, err := read()
	got := hostshare.FromLog(offers)["desktop"]
	if err != nil || !in || len(got) != 1 || got[0].Name != "github" {
		t.Fatalf("offered: %v %v %+v", in, err, got)
	}

	do(acpsys.Change{Op: acpsys.OpWithdraw, Subject: o.Subject("desktop")})
	save()
	if offers, in, err := read(); err != nil || !in || len(offers) != 0 {
		t.Fatalf("withdrawn: %v %v %v", offers, in, err)
	}

	// A log that does not read keeps the host in a system, and says why.
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, in, err := read(); err == nil || !in {
		t.Fatalf("a bad log: %v %v", in, err)
	}
}
