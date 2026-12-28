package dundpeer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// oldHello is the hello a dund of the build before the typed registry
// (86dc6b0f) says, its name and build aside: no gen, its caps as that
// build's Manager.hello made them for a dund that serves test.echo and
// echo streams.
const oldHello = `{"name":"anvil","build":"old","min":2,"max":2,"caps":["echo","fwd.open","peer.hello","peer.list","peer.ping","st.open","test.echo"]}`

// The wire a dund of the build before the typed registry speaks, as
// literals: the frames it sends and the answers it expects, each captured
// from that build's encoder (this test passed at 86dc6b0f's code). The
// test plays that peer on a sealed path to b, both ways: its requests are
// answered with the same bytes, and b's requests to it are the same bytes.
// A change to a type's name, body, reply or caps fails here.
func TestWireUnchangedForAnOldPeer(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	serveWireTestTypes(b.m)
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)

	frames := make(chan []byte, 64)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		defer close(frames)
		for {
			f, err := c.ReadMsg()
			if err != nil {
				return
			}
			pt, err := h.path.rx.open(f)
			if err != nil {
				return
			}
			select {
			case frames <- pt:
			case <-stop:
				return
			}
		}
	}()
	send := func(s string) {
		t.Helper()
		if err := c.WriteMsg(h.path.tx.seal([]byte(s))); err != nil {
			t.Fatal(err)
		}
	}
	next := func() string {
		t.Helper()
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatal("b's frames ended")
				}
				if string(f) == `{"type":"link.ping"}` {
					continue
				}
				return string(f)
			case <-testwait.After(t):
				t.Fatal("no frame from b before the test's deadline")
			}
		}
	}
	idRE := regexp.MustCompile(`^\{"id":(\d+),`)
	idOf := func(f string) (string, string) { // its id, and the frame with the id as N
		m := idRE.FindStringSubmatch(f)
		if m == nil {
			t.Fatalf("not a request: %s", f)
		}
		return m[1], `{"id":N,` + f[len(m[0]):]
	}
	const helloBody = `{"caps":["echo","fwd.open","peer.hello","peer.list","peer.ping","st.open","test.echo"],"max":2,"min":2}`
	helloOf := func(raw json.RawMessage) string { // a hello, its name, build, candidates and gen aside
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("a hello: %s", raw)
		}
		for _, k := range []string{"name", "build", "candidates", "gen"} {
			delete(m, k)
		}
		out, _ := json.Marshal(m)
		return string(out)
	}

	// The hello each way.
	send(`{"id":1,"type":"peer.hello","body":` + oldHello + `}`)
	var l *Link
	for replied := false; !replied || l == nil; {
		f := next()
		var e Envelope
		if err := json.Unmarshal([]byte(f), &e); err != nil {
			t.Fatal(err)
		}
		switch {
		case e.Re == 1:
			if e.Error != "" || helloOf(e.Body) != helloBody {
				t.Fatalf("b's answer to the old hello: %s\nwant its body as %s", f, helloBody)
			}
			replied = true
		case e.ID != 0 && e.Type == ReqHello:
			if helloOf(e.Body) != helloBody {
				t.Fatalf("b's hello: %s\nwant its body as %s", f, helloBody)
			}
			l = b.m.Link("anvil")
			send(`{"re":` + idRE.FindStringSubmatch(f)[1] + `,"body":` + oldHello + `}`)
		default:
			t.Fatalf("a frame the old wire does not have here: %s", f)
		}
	}
	select {
	case <-l.Ready():
	case <-testwait.After(t):
		t.Fatal("b's link to the old peer did not become ready")
	}

	// The old peer's requests, and b's answers.
	for _, x := range []struct{ req, want string }{
		{`{"id":2,"type":"peer.ping","body":{}}`, `{"re":2,"body":{"pong":true}}`},
		{`{"id":3,"type":"peer.ping","body":null}`, `{"re":3,"body":{"pong":true}}`},
		{`{"id":4,"type":"peer.ping"}`, `{"re":4,"body":{"pong":true}}`},
		{`{"id":5,"type":"peer.list","body":{}}`, `{"re":5,"body":[]}`},
		{`{"id":6,"type":"test.echo","body":"hi"}`, `{"re":6,"body":"hi"}`},
		{`{"id":6,"type":"test.echo","body":"again"}`, `{"re":6,"body":"hi"}`}, // its reply is kept
		{`{"id":7,"type":"fwd.open","body":{"to":"nobody","s":1}}`, `{"re":7,"error":"fwd.open: no peer with that key here"}`},
		{`{"id":8,"type":"no.such","body":{}}`, `{"re":8,"error":"unknown request \"no.such\""}`},
		{`{"id":9,"type":"st.open","body":{"type":"echo","s":1,"head":"x"}}`, `{"re":9,"body":{}}`},
		{``, `{"type":"st.data","body":{"s":1,"n":1,"d":"Ingi"}}`}, // the head, back
		{`{"type":"st.data","body":{"s":1,"own":true,"n":1,"d":"aGk="}}`, `{"type":"st.data","body":{"s":1,"n":2,"d":"aGk="}}`},
	} {
		if x.req != "" {
			send(x.req)
		}
		if f := next(); f != x.want {
			t.Fatalf("to %s\nb sent %s\nwant   %s", x.req, f, x.want)
		}
	}
	send(`{"type":"st.close","body":{"s":1,"own":true}}`)

	// b's requests to the old peer, and its answers.
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	for _, x := range []struct {
		name, want, reply string
		call              func() error
	}{
		{"ping", `{"id":N,"type":"peer.ping","body":{}}`, `{"pong":true}`, func() error { return wireCallPing(ctx, l) }},
		{"peer list", `{"id":N,"type":"peer.list","body":{}}`, `[{"name":"cobalt","key":"a2V5"}]`, func() error {
			list, err := wireCallPeerList(ctx, l)
			if err == nil && (len(list) != 1 || list[0] != HubPeer{Name: "cobalt", Key: "a2V5"}) {
				err = errors.New("the list as read: " + jsonOf(list))
			}
			return err
		}},
		{"echo", `{"id":N,"type":"test.echo","body":"hi"}`, `"hi"`, func() error {
			got, err := wireCallEcho(ctx, l, "hi")
			if err == nil && got != "hi" {
				err = errors.New("the echo as read: " + got)
			}
			return err
		}},
		{"a stream", `{"id":N,"type":"st.open","body":{"type":"echo","s":1,"head":"x"}}`, `{}`, func() error {
			s, err := wireOpenEcho(ctx, l, "x")
			if err == nil {
				err = s.Write([]byte("hi"))
			}
			return err
		}},
	} {
		res := make(chan error, 1)
		go func() { res <- x.call() }()
		id, f := idOf(next())
		if f != x.want {
			t.Fatalf("b's %s: %s\nwant %s", x.name, f, x.want)
		}
		send(`{"re":` + id + `,"body":` + x.reply + `}`)
		if err := recvErr(t, res); err != nil {
			t.Fatalf("b's %s: %v", x.name, err)
		}
	}
	if f, want := next(), `{"type":"st.data","body":{"s":1,"own":true,"n":1,"d":"aGk="}}`; f != want {
		t.Fatalf("b's stream message: %s\nwant %s", f, want)
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// echoStream writes the head back, then each message, until the opener
// closes.
func echoStream(_ context.Context, _ *Link, head json.RawMessage, s *Stream) error {
	if err := s.Write(head); err != nil {
		return err
	}
	for {
		m, err := s.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.Write(m); err != nil {
			return err
		}
	}
}

// The wire test's calls, by the API of the build.

func serveWireTestTypes(m *Manager) {
	m.Handle("test.echo", func(_ context.Context, _ *Link, body json.RawMessage) (any, error) { return body, nil })
	m.HandleStream("echo", echoStream)
}

func wireCallPing(ctx context.Context, l *Link) error {
	_, err := l.Call(ctx, ReqPing, struct{}{})
	return err
}

func wireCallPeerList(ctx context.Context, l *Link) ([]HubPeer, error) {
	b, err := l.Call(ctx, ReqPeerList, struct{}{})
	if err != nil {
		return nil, err
	}
	var list []HubPeer
	err = json.Unmarshal(b, &list)
	return list, err
}

func wireCallEcho(ctx context.Context, l *Link, s string) (string, error) {
	b, err := l.Call(ctx, "test.echo", s)
	if err != nil {
		return "", err
	}
	var out string
	err = json.Unmarshal(b, &out)
	return out, err
}

func wireOpenEcho(ctx context.Context, l *Link, head string) (*Stream, error) {
	return l.OpenStream(ctx, "echo", head)
}
