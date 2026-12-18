package tunnel

// securelink against the desk's vectors (desk/src/relay/vectors.json, made
// by internal/pairing with flynn/noise and checked by the desk's noise.ts):
// with the vectors' keys and ephemerals, both handshake messages and every
// transport message are the recorded bytes.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/securelink"
)

type hexBytes []byte

func (b *hexBytes) UnmarshalJSON(p []byte) error {
	var s string
	if err := json.Unmarshal(p, &s); err != nil {
		return err
	}
	v, err := hex.DecodeString(s)
	*b = v
	return err
}

type fixedRand []byte

func (f fixedRand) Read(p []byte) (int, error) { return copy(p, f), nil }

func TestSecurelinkMatchesTheDesksVectors(t *testing.T) {
	raw, err := os.ReadFile("../../desk/src/relay/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var all struct {
		Noise struct {
			Prologue   string   `json:"prologue"`
			DevStatic  hexBytes `json:"devStatic"`
			HostStatic hexBytes `json:"hostStatic"`
			DevEph     hexBytes `json:"devEph"`
			HostEph    hexBytes `json:"hostEph"`
			Payload1   string   `json:"payload1"`
			Payload2   string   `json:"payload2"`
			Msg1       hexBytes `json:"msg1"`
			Msg2       hexBytes `json:"msg2"`
			Transport  []struct {
				FromDevice bool     `json:"fromDevice"`
				Plain      string   `json:"plain"`
				Cipher     hexBytes `json:"cipher"`
			} `json:"transport"`
			Frames []struct {
				Type    byte     `json:"type"`
				Seq     uint64   `json:"seq"`
				Ack     uint64   `json:"ack"`
				Op      byte     `json:"op"`
				Stream  uint32   `json:"stream"`
				Flags   byte     `json:"flags"`
				Body    string   `json:"body"`
				Encoded hexBytes `json:"encoded"`
			} `json:"frames"`
		} `json:"noise"`
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	v := all.Noise
	if v.Prologue != Prologue {
		t.Fatalf("the vectors' prologue %q, the tunnel's %q", v.Prologue, Prologue)
	}
	dev, err := KeypairFromPrivate(v.DevStatic)
	if err != nil {
		t.Fatal(err)
	}
	host, err := KeypairFromPrivate(v.HostStatic)
	if err != nil {
		t.Fatal(err)
	}

	a, b := pipe()
	var mu sync.Mutex
	var fromDev, fromHost [][]byte
	a.sniff = func(m []byte) { mu.Lock(); fromDev = append(fromDev, append([]byte(nil), m...)); mu.Unlock() }
	b.sniff = func(m []byte) { mu.Lock(); fromHost = append(fromHost, append([]byte(nil), m...)); mu.Unlock() }
	done := make(chan *securelink.Transport, 1)
	go func() {
		tr, _, err := securelink.Respond(context.Background(), b, securelink.RespConfig{Prologue: Prologue, Static: host, Random: fixedRand(v.HostEph),
			Verify: func(h securelink.Hello) (securelink.Accepted, error) {
				if string(h.Payload) != v.Payload1 {
					t.Errorf("payload1 %q", h.Payload)
				}
				return securelink.Accepted{Reply: []byte(v.Payload2)}, nil
			}})
		if err != nil {
			t.Error(err)
		}
		done <- tr
	}()
	dtr, reply, err := securelink.Initiate(context.Background(), a, securelink.InitConfig{Prologue: Prologue, Static: dev,
		PeerStatic: host.Public, Payload: []byte(v.Payload1), Random: fixedRand(v.DevEph)})
	if err != nil {
		t.Fatal(err)
	}
	htr := <-done
	if string(reply) != v.Payload2 {
		t.Fatalf("payload2 %q", reply)
	}
	mu.Lock()
	if !bytes.Equal(fromDev[0], v.Msg1) || !bytes.Equal(fromHost[0], v.Msg2) {
		t.Fatalf("handshake messages differ:\nmsg1 %x\nwant %x\nmsg2 %x\nwant %x", fromDev[0], v.Msg1, fromHost[0], v.Msg2)
	}
	mu.Unlock()
	for i, tr := range v.Transport {
		from, to, side := dtr, htr, &fromDev
		if !tr.FromDevice {
			from, to, side = htr, dtr, &fromHost
		}
		if err := from.Write([]byte(tr.Plain)); err != nil {
			t.Fatal(err)
		}
		if p, err := to.Read(); err != nil || string(p) != tr.Plain {
			t.Fatalf("transport %d: %q %v", i, p, err)
		}
		mu.Lock()
		got := (*side)[len(*side)-1]
		mu.Unlock()
		if !bytes.Equal(got, tr.Cipher) {
			t.Fatalf("transport %d: %x, want %x", i, got, tr.Cipher)
		}
	}
	for i, f := range v.Frames {
		var inner []byte
		if f.Type == 1 {
			inner = EncodeStreamFrame(f.Op, f.Stream, f.Flags, []byte(f.Body))
		}
		if got := EncodeFrame(f.Type, f.Seq, f.Ack, inner); !bytes.Equal(got, f.Encoded) {
			t.Fatalf("frame %d: %x, want %x", i, got, f.Encoded)
		}
	}
}
