package dundpeer

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"sync"
)

// The request registry (docs/multi-host.md "Request types";
// docs/notes/api-stack.md increment f). Each request and stream type on a
// link is declared once, as a package var: its name, its Go structs, and
// for a request its class and resend rule. The link reads the class and
// the rule from here by a frame's type (dispatch, answer); callers send by
// the declared type (Request.Call, StreamType.Open); Manager.Handle takes a
// handler made from one. internal/dundpeer/peerschema's test renders the
// registry and compares it to a committed file.

// Class is which of the far end's caps a request counts against there.
type Class string

const (
	// ClassHello is peer.hello's alone: answered in the read loop, in
	// order, with no slot.
	ClassHello Class = "hello"
	// ClassControl is the link's own requests: controlMax at once.
	ClassControl Class = "control"
	// ClassWork is the peer's work: inflightMax at once.
	ClassWork Class = "work"
)

// Resend is what the far end does with a request sent again (on a new
// path after one dropped) that it has answered.
type Resend string

const (
	// RunsAgain: it runs again; it answers the state now and changes
	// nothing.
	RunsAgain Resend = "runs again"
	// ReplyCached: the kept reply is sent (the last replyKeep); it must not
	// run twice.
	ReplyCached Resend = "reply cached"
)

// Type is one declared type, as the registry has it.
type Type struct {
	Name   string
	Stream bool   // a stream type (st.open's type); else a request type
	Class  Class  // a request's
	Resend Resend // a request's
	// In is a request's body or a stream's head; Out a request's reply.
	In, Out reflect.Type
	// Msgs is a stream's messages.
	Msgs []Msg
}

// Msg is one kind of message on a stream: its name (a tag, or what it is)
// and its Go type; nil for a message with no content.
type Msg struct {
	Name string
	Type reflect.Type
}

var (
	regMu    sync.RWMutex
	registry = map[string]*Type{}
)

func declare(t Type) *Type {
	regMu.Lock()
	defer regMu.Unlock()
	if registry[t.Name] != nil {
		panic(fmt.Sprintf("dundpeer: the peer type %q is declared twice", t.Name))
	}
	p := &t
	registry[t.Name] = p
	return p
}

// Types is every declared type, by name.
func Types() []Type {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Type, 0, len(registry))
	for _, t := range registry {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// policy is a request type's class and resend rule. A type the registry
// lacks (a peer's newer type, or none) is work with its reply cached: it is
// answered "unknown request", once.
func policy(name string) (Class, Resend) {
	regMu.RLock()
	t := registry[name]
	regMu.RUnlock()
	if t == nil || t.Stream {
		return ClassWork, ReplyCached
	}
	return t.Class, t.Resend
}

// Declared is a declared type: a Request or a StreamType.
type Declared interface {
	Name() string
	declared() *Type
}

// Request is a declared request type: a body Req, a reply Resp.
type Request[Req, Resp any] struct{ t *Type }

// NewRequest declares a request type. It panics when name is declared
// already.
func NewRequest[Req, Resp any](name string, c Class, r Resend) Request[Req, Resp] {
	return Request[Req, Resp]{declare(Type{Name: name, Class: c, Resend: r,
		In: reflect.TypeFor[Req](), Out: reflect.TypeFor[Resp]()})}
}

// Name is the type's name on the wire.
func (r Request[Req, Resp]) Name() string { return r.t.Name }

func (r Request[Req, Resp]) declared() *Type { return r.t }

// Call sends req to the peer and waits for its reply (Link.call).
func (r Request[Req, Resp]) Call(ctx context.Context, l *Link, req Req) (Resp, error) {
	var out Resp
	b, err := l.call(ctx, r.t.Name, req)
	if err != nil {
		return out, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			return out, fmt.Errorf("%s's reply: %w", r.t.Name, err)
		}
	}
	return out, nil
}

// Handler is f as the type's handler, for Manager.Handle. A body that does
// not decode into Req is refused with the decoder's error; no body is
// Req's zero value.
func (r Request[Req, Resp]) Handler(f func(ctx context.Context, l *Link, req Req) (Resp, error)) Handler {
	return Handler{t: r.t, req: func(ctx context.Context, l *Link, body json.RawMessage) (any, error) {
		var in Req
		if len(body) > 0 {
			if err := json.Unmarshal(body, &in); err != nil {
				return nil, err
			}
		}
		return f(ctx, l, in)
	}}
}

// StreamType is a declared stream type, its head Head.
type StreamType[Head any] struct{ t *Type }

// NewStream declares a stream type and its messages. It panics when name
// is declared already.
func NewStream[Head any](name string, msgs ...Msg) StreamType[Head] {
	return StreamType[Head]{declare(Type{Name: name, Stream: true, In: reflect.TypeFor[Head](), Msgs: msgs})}
}

// Name is the type's name on the wire (st.open's type).
func (s StreamType[Head]) Name() string { return s.t.Name }

func (s StreamType[Head]) declared() *Type { return s.t }

// Open opens a stream of the type to the peer, sending head; it returns
// once the peer took it (or refused: its error).
func (s StreamType[Head]) Open(ctx context.Context, l *Link, head Head) (*Stream, error) {
	return l.openStream(ctx, s.t.Name, head)
}

// Handler is f as the type's handler, for Manager.Handle. The stream is
// closed when f returns: cleanly for nil, else with its error said to the
// opener. A head that does not decode into Head closes it with the
// decoder's error.
func (s StreamType[Head]) Handler(f func(ctx context.Context, l *Link, head Head, st *Stream) error) Handler {
	name := s.t.Name
	return Handler{t: s.t, stream: func(ctx context.Context, l *Link, raw json.RawMessage, st *Stream) error {
		var hd Head
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &hd); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return f(ctx, l, hd, st)
	}}
}

// Handler serves one declared type: made by Request.Handler or
// StreamType.Handler, given to Manager.Handle.
type Handler struct {
	t      *Type
	req    func(ctx context.Context, l *Link, body json.RawMessage) (any, error)
	stream func(ctx context.Context, l *Link, head json.RawMessage, s *Stream) error
}
