package pairing

// The cross-language vectors: Go makes them (go test -run TestVectors
// ./internal/pairing -update) into desk/src/relay/vectors.json, and both
// Go (here) and the desk (desk/src/relay/vectors.test.ts) check their own
// implementations against them: the Noise handshake and transport, Noise's
// rekey, CPace, the pairing channel's keys, the system's signed entries and
// mailbox ids, TOTP, and the word list.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"filippo.io/cpace"
	"github.com/flynn/noise"
	"github.com/gtank/ristretto255"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/tunnel"
	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/hkdf"
)

var update = flag.Bool("update", false, "write desk/src/relay/vectors.json")

const vectorsPath = "../../desk/src/relay/vectors.json"

func h32(label string) []byte {
	s := sha256.Sum256([]byte("dun test vector: " + label))
	return s[:]
}

func h64(label string) []byte { return append(h32(label+" 1"), h32(label+" 2")...) }

type hexb []byte

func (b hexb) MarshalJSON() ([]byte, error) { return json.Marshal(hex.EncodeToString(b)) }
func (b *hexb) UnmarshalJSON(p []byte) error {
	var s string
	if err := json.Unmarshal(p, &s); err != nil {
		return err
	}
	v, err := hex.DecodeString(s)
	*b = v
	return err
}

type noiseVec struct {
	Prologue     string   `json:"prologue"`
	DevStatic    hexb     `json:"devStatic"`
	DevStaticPub hexb     `json:"devStaticPub"`
	HostStatic   hexb     `json:"hostStatic"`
	HostPub      hexb     `json:"hostStaticPub"`
	DevEph       hexb     `json:"devEph"`
	DevEphPub    hexb     `json:"devEphPub"`
	HostEph      hexb     `json:"hostEph"`
	HostEphPub   hexb     `json:"hostEphPub"`
	Payload1     string   `json:"payload1"`
	Payload2     string   `json:"payload2"`
	Msg1         hexb     `json:"msg1"`
	Msg2         hexb     `json:"msg2"`
	Transport    []trans  `json:"transport"`
	Rekey        rekeyVec `json:"rekey"`
	Frames       []frameV `json:"frames"`
}

type trans struct {
	FromDevice bool   `json:"fromDevice"`
	Plain      string `json:"plain"`
	Cipher     hexb   `json:"cipher"`
}

type rekeyVec struct {
	Key     hexb `json:"key"`
	Rekeyed hexb `json:"rekeyed"`
}

// frameV is a session frame and a stream frame inside it, encoded.
type frameV struct {
	Type    int    `json:"type"`
	Seq     uint64 `json:"seq"`
	Ack     uint64 `json:"ack"`
	Op      int    `json:"op"`
	Stream  uint32 `json:"stream"`
	Flags   int    `json:"flags"`
	Body    string `json:"body"`
	Encoded hexb   `json:"encoded"`
}

type cpaceVec struct {
	Code      string `json:"code"`
	Nameplate int    `json:"nameplate"`
	Context   hexb   `json:"context"` // ContextInfo serialized
	Salt      hexb   `json:"salt"`
	ScalarA   hexb   `json:"scalarA"` // 64 uniform bytes
	ScalarB   hexb   `json:"scalarB"`
	Generator hexb   `json:"generator"`
	MsgA      hexb   `json:"msgA"`
	MsgB      hexb   `json:"msgB"`
	Key       hexb   `json:"key"`
	ToClaimer hexb   `json:"toClaimer"` // the AES key
	ToIssuer  hexb   `json:"toIssuer"`
	HelloCT   hexb   `json:"helloCipher"` // {"t":"hello"} claimer → issuer, message 0
}

type systemVec struct {
	DeviceSeed hexb   `json:"deviceSeed"`
	DevicePub  hexb   `json:"devicePub"`
	DeviceDH   hexb   `json:"deviceDH"`
	HostSeed   hexb   `json:"hostSeed"`
	HostPub    hexb   `json:"hostPub"`
	System     hexb   `json:"system"`
	At         int64  `json:"at"`
	Signed     hexb   `json:"signed"` // the genesis entry's signed bytes
	Sig        hexb   `json:"sig"`
	Hash       hexb   `json:"hash"`
	Attest     hexb   `json:"attest"` // the host's attestation of it
	Mailbox    string `json:"mailbox"`
	EntryJSON  string `json:"entryJSON"` // as Go marshals it
}

type totpVec struct {
	Secret  string `json:"secret"` // base32
	Unix    int64  `json:"unix"`
	Code    string `json:"code"`
	OtpAuth string `json:"otpauth"`
}

type vectors struct {
	WordsSHA256 string    `json:"wordsSHA256"`
	Noise       noiseVec  `json:"noise"`
	CPace       cpaceVec  `json:"cpace"`
	System      systemVec `json:"system"`
	Log         logVec    `json:"log"`
	TOTP        totpVec   `json:"totp"`
	JoinNumber  numberVec `json:"joinNumber"`
}

// numberVec is the join number (docs/relay.md "Either side shows the
// code"): the CPace key 00..1f, D1's key 32×01, D2's 32×02, N 7.
type numberVec struct {
	Key    hexb   `json:"key"`
	D1     hexb   `json:"d1"`
	D2     hexb   `json:"d2"`
	N      int    `json:"n"`
	Number string `json:"number"`
}

func makeNumber(t *testing.T) numberVec {
	v := numberVec{Key: make([]byte, 32), D1: bytes.Repeat([]byte{1}, 32), D2: bytes.Repeat([]byte{2}, 32), N: 7}
	for i := range v.Key {
		v.Key[i] = byte(i)
	}
	v.Number = JoinNumber(v.Key, v.D1, v.D2, v.N)
	if v.Number != "77" { // the doc's vector
		t.Fatalf("the join number vector is %s, the doc says 77", v.Number)
	}
	return v
}

// logVec is the membership log's bytes (docs/relay.md "The bytes"): a
// create, then an add that follows it, signed by the same device; the
// origin label of the system.
type logVec struct {
	Label      string `json:"label"`
	CreateSign hexb   `json:"createSigned"`
	CreateSig  hexb   `json:"createSig"`
	CreateHash hexb   `json:"createHash"`
	AddSigned  hexb   `json:"addSigned"`
	AddSig     hexb   `json:"addSig"`
	AddHash    hexb   `json:"addHash"`
	SetSigned  hexb   `json:"setSigned"` // a set with a subject and value, two parents
	AddJSON    string `json:"addJSON"`   // as Go marshals it
}

// noiseSuite is the tunnel's cipher suite in flynn/noise, which made these
// vectors before the tunnel moved onto agentkit/securelink (a test-only
// dependency now; internal/tunnel's vectors_test checks securelink against
// these bytes).
func noiseSuite() noise.CipherSuite {
	return noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)
}

type fixed []byte

func (f fixed) Read(p []byte) (int, error) { return copy(p, f), nil }

func makeNoise(t *testing.T) noiseVec {
	v := noiseVec{Prologue: tunnel.Prologue, DevStatic: h32("dev static"), HostStatic: h32("host static"), DevEph: h32("dev eph"), HostEph: h32("host eph"),
		Payload1: `{"v":1,"recv":0}`, Payload2: `{"v":1,"session":"S","recv":0,"resumed":false}`}
	kp := func(priv []byte) noise.DHKey {
		k, err := noise.DH25519.GenerateKeypair(fixed(priv))
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	ds, hs, de, he := kp(v.DevStatic), kp(v.HostStatic), kp(v.DevEph), kp(v.HostEph)
	v.DevStaticPub, v.HostPub, v.DevEphPub, v.HostEphPub = ds.Public, hs.Public, de.Public, he.Public
	ini, err := noise.NewHandshakeState(noise.Config{CipherSuite: noiseSuite(), Random: fixed(v.DevEph), Pattern: noise.HandshakeIK, Initiator: true, Prologue: []byte(v.Prologue), StaticKeypair: ds, PeerStatic: hs.Public})
	if err != nil {
		t.Fatal(err)
	}
	res, err := noise.NewHandshakeState(noise.Config{CipherSuite: noiseSuite(), Random: fixed(v.HostEph), Pattern: noise.HandshakeIK, Prologue: []byte(v.Prologue), StaticKeypair: hs})
	if err != nil {
		t.Fatal(err)
	}
	m1, _, _, err := ini.WriteMessage(nil, []byte(v.Payload1))
	if err != nil {
		t.Fatal(err)
	}
	if p, _, _, err := res.ReadMessage(nil, m1); err != nil || string(p) != v.Payload1 {
		t.Fatal(err)
	}
	m2, hc1, hc2, err := res.WriteMessage(nil, []byte(v.Payload2))
	if err != nil {
		t.Fatal(err)
	}
	p, dc1, dc2, err := ini.ReadMessage(nil, m2)
	if err != nil || string(p) != v.Payload2 {
		t.Fatal(err)
	}
	v.Msg1, v.Msg2 = m1, m2
	for i, tr := range []trans{{true, "first from the device", nil}, {false, "first from the host", nil}, {true, "second from the device", nil}, {true, "", nil}, {false, "second from the host", nil}} {
		var ct []byte
		if tr.FromDevice {
			ct, err = dc1.Encrypt(nil, nil, []byte(tr.Plain))
			if _, err := hc1.Decrypt(nil, nil, ct); err != nil {
				t.Fatal(i, err)
			}
		} else {
			ct, err = hc2.Encrypt(nil, nil, []byte(tr.Plain))
			if _, err := dc2.Decrypt(nil, nil, ct); err != nil {
				t.Fatal(i, err)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		tr.Cipher = ct
		v.Transport = append(v.Transport, tr)
	}
	var k [32]byte
	copy(k[:], h32("rekey"))
	cs := noise.UnsafeNewCipherState(noiseSuite(), k, 0)
	cs.Rekey()
	nk := cs.UnsafeKey()
	v.Rekey = rekeyVec{Key: k[:], Rekeyed: nk[:]}
	for _, f := range []frameV{
		{Type: 1, Seq: 1, Ack: 0, Op: tunnel.OpOpen, Stream: 1, Body: `{"kind":"http","method":"GET","path":"/agents"}`},
		{Type: 1, Seq: 7, Ack: 3, Op: tunnel.OpData, Stream: 5, Flags: tunnel.FlagFin | tunnel.FlagBinary, Body: "hello"},
		{Type: 2, Seq: 0, Ack: 9},
	} {
		var inner []byte
		if f.Type == 1 {
			inner = tunnel.EncodeStreamFrame(byte(f.Op), f.Stream, byte(f.Flags), []byte(f.Body))
		}
		f.Encoded = tunnel.EncodeFrame(byte(f.Type), f.Seq, f.Ack, inner)
		v.Frames = append(v.Frames, f)
	}
	return v
}

// cpaceSerialize is filippo.io/cpace's ContextInfo serialization.
func cpaceSerialize(idA, idB string, ad []byte) []byte {
	b := &cryptobyte.Builder{}
	for _, in := range [][]byte{[]byte("cpace-r255"), []byte(idA), []byte(idB), ad} {
		b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(in) })
	}
	return b.BytesOrPanic()
}

// mirrorCPace is filippo.io/cpace's math with chosen randomness, so the
// vectors are fixed; TestCPaceMirror checks it against the library.
func mirrorGenerator(code string, salt, ctx []byte) *ristretto255.Element {
	r := hkdf.New(sha256.New, []byte(code), salt, ctx)
	b := make([]byte, 64)
	_, _ = io.ReadFull(r, b)
	return ristretto255.NewElement().FromUniformBytes(b)
}

func mirrorExchange(code string, ctx, msgA, scalarB []byte) (msgB, key []byte) {
	salt := msgA[:16]
	b := ristretto255.NewScalar().FromUniformBytes(scalarB)
	B := mirrorGenerator(code, salt, ctx)
	B.ScalarMult(b, B)
	msgB = B.Encode(nil)
	A := ristretto255.NewElement()
	if err := A.Decode(msgA[16:]); err != nil {
		panic(err)
	}
	K := ristretto255.NewElement().ScalarMult(b, A)
	m := hmac.New(sha256.New, append(append([]byte(nil), msgA...), msgB...))
	m.Write(K.Encode(nil))
	return msgB, m.Sum(nil)
}

func makeCPace(t *testing.T) cpaceVec {
	c, err := ParseCode("7-guitar-orbit-velvet")
	if err != nil {
		t.Fatal(err)
	}
	v := cpaceVec{Code: c.String(), Nameplate: c.Nameplate, Salt: h32("salt")[:16], ScalarA: h64("scalar a"), ScalarB: h64("scalar b")}
	v.Context = cpaceSerialize(IDIssuer, IDClaimer, []byte(label+" nameplate 7"))
	G := mirrorGenerator(v.Code, v.Salt, v.Context)
	v.Generator = G.Encode(nil)
	a := ristretto255.NewScalar().FromUniformBytes(v.ScalarA)
	A := ristretto255.NewElement().ScalarMult(a, G)
	v.MsgA = A.Encode(append([]byte(nil), v.Salt...))
	v.MsgB, v.Key = mirrorExchange(v.Code, v.Context, v.MsgA, v.ScalarB)
	// The issuer's side, from msgB: the same key.
	B := ristretto255.NewElement()
	if err := B.Decode(v.MsgB); err != nil {
		t.Fatal(err)
	}
	K := ristretto255.NewElement().ScalarMult(a, B)
	m := hmac.New(sha256.New, append(append([]byte(nil), v.MsgA...), v.MsgB...))
	m.Write(K.Encode(nil))
	if !hmac.Equal(m.Sum(nil), v.Key) {
		t.Fatal("the mirror's two sides disagree")
	}
	for _, d := range []struct {
		info string
		out  *hexb
	}{{label + " issuer to claimer", &v.ToClaimer}, {label + " claimer to issuer", &v.ToIssuer}} {
		k := make([]byte, 32)
		_, _ = io.ReadFull(hkdf.Expand(sha256.New, v.Key, []byte(d.info)), k)
		*d.out = k
	}
	ch, err := newChannel(nil, append([]byte(nil), v.Key...), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	v.HelloCT = ch.send.Seal(nil, nonce(0), []byte(`{"t":"hello"}`), []byte(label))
	return v
}

func makeSystem(t *testing.T) systemVec {
	v := systemVec{DeviceSeed: h32("device seed"), HostSeed: h32("host seed"), DeviceDH: h32("device dh pub (any 32 bytes)"), System: h32("system")[:16], At: 1_800_000_000_000}
	dev := ed25519.NewKeyFromSeed(v.DeviceSeed)
	host := ed25519.NewKeyFromSeed(v.HostSeed)
	v.DevicePub = hexb(dev.Public().(ed25519.PublicKey))
	v.HostPub = hexb(host.Public().(ed25519.PublicKey))
	e := acpsys.Entry{System: v.System, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: v.DevicePub, DH: v.DeviceDH, Name: "Carl's phone", SysName: "Personal ✓", At: v.At}
	e.Sign(dev)
	v.Signed, v.Sig, v.Hash = e.SignedBytes(), e.Sig, e.Hash()
	e.Attest(host)
	v.Attest = e.Att[0].Sig
	v.Mailbox = acpsys.MailboxID(v.HostPub)
	b, _ := json.Marshal(e)
	v.EntryJSON = string(b)
	if _, err := acpsys.Verify([]acpsys.Entry{e}, 0); err != nil {
		t.Fatal(err)
	}
	return v
}

func makeLog(t *testing.T, sv systemVec) logVec {
	dev := ed25519.NewKeyFromSeed(sv.DeviceSeed)
	c := acpsys.Change{System: sv.System, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: sv.DevicePub, DH: sv.DeviceDH, Name: "Carl's phone", SysName: "Personal ✓", At: sv.At}
	c.Sign(dev)
	l, err := acpsys.NewLog(c)
	if err != nil {
		t.Fatal(err)
	}
	add := l.Prepare(acpsys.Change{Op: acpsys.OpAdd, Kind: acpsys.KindHost, Key: sv.HostPub, DH: h32("host dh pub"), Name: "box", At: sv.At + 1})
	add.Sign(dev)
	b, _ := json.Marshal(add)
	set := acpsys.Change{System: sv.System, Parents: [][]byte{add.Hash(), c.Hash()}, Op: acpsys.OpSet, Subject: "lock.enforce", Value: []byte("1"), At: sv.At + 2, By: sv.DevicePub}
	return logVec{Label: sysorigin.Label(sv.System), CreateSign: c.SignedBytes(), CreateSig: c.Sig, CreateHash: c.Hash(),
		AddSigned: add.SignedBytes(), AddSig: add.Sig, AddHash: add.Hash(), SetSigned: set.SignedBytes(), AddJSON: string(b)}
}

func makeTOTP() totpVec {
	secret := h32("totp secret")[:acpsys.TOTPSecretLen]
	s := acpsys.TOTPSecretString(secret)
	unix := int64(1_800_000_015)
	return totpVec{Secret: s, Unix: unix, Code: acpsys.HOTP(secret, acpsys.TOTPCounter(time.Unix(unix, 0))),
		OtpAuth: "otpauth://totp/dun:Personal?secret=" + s + "&issuer=dun&algorithm=SHA1&digits=6&period=30"}
}

func makeVectors(t *testing.T) vectors {
	sys := makeSystem(t)
	ws := sha256.Sum256([]byte(strings.Join(codeWords[:], "\n")))
	return vectors{WordsSHA256: hex.EncodeToString(ws[:]), Noise: makeNoise(t), CPace: makeCPace(t), System: sys, Log: makeLog(t, sys), TOTP: makeTOTP(), JoinNumber: makeNumber(t)}
}

func TestVectors(t *testing.T) {
	got := makeVectors(t)
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if *update {
		if err := os.WriteFile(vectorsPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("%v (go test ./internal/pairing -run TestVectors -update makes it)", err)
	}
	if !bytes.Equal(b, want) {
		t.Fatal("the Go implementation no longer makes desk/src/relay/vectors.json (an intended change: -update, and the desk's tests must pass too)")
	}
}

// TestCPaceMirror checks the vectors' CPace math against filippo.io/cpace
// itself, both ways.
func TestCPaceMirror(t *testing.T) {
	c, _ := ParseCode("12-acorn-willow-tiger")
	ctx := cpaceSerialize(IDIssuer, IDClaimer, []byte(label+" nameplate 12"))
	msgA, st, err := cpace.Start(c.String(), ContextInfo(c.Nameplate))
	if err != nil {
		t.Fatal(err)
	}
	msgB, key := mirrorExchange(c.String(), ctx, msgA, h64("b"))
	k2, err := st.Finish(msgB)
	if err != nil {
		t.Fatal(err)
	}
	if !hmac.Equal(key, k2) {
		t.Fatal("the mirror and filippo.io/cpace disagree")
	}
}

// TestWordsMatchDesk checks desk/src/relay/words.ts holds the same list.
func TestWordsMatchDesk(t *testing.T) {
	b, err := os.ReadFile("../../desk/src/relay/words.ts")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range strings.Split(string(b), "\"") {
		if f != "" && strings.Trim(f, "abcdefghijklmnopqrstuvwxyz") == "" {
			got = append(got, f)
		}
	}
	if strings.Join(got, " ") != strings.Join(codeWords[:], " ") {
		t.Fatalf("desk/src/relay/words.ts differs from words.go (%d words)", len(got))
	}
}
