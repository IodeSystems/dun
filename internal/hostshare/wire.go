package hostshare

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// What goes between two dunds (docs/multi-host.md "Sharing providers and
// MCP servers"):
//
//	share.list   a request: the offers the owner makes to the asker, with
//	             the asker's use of each today
//	share.http   a stream (dundpeer.Link.OpenStream): one HTTP exchange
//	             with what the owner offers, the caller's request in,
//	             the owner's answer out
//
// A share.http stream's head is a callHead. Its messages are tagged by
// their first byte: the caller sends 'B' (a piece of the request's body)
// then 'E' (the body is over); the owner answers 'H' (a respHead, JSON)
// then 'B' pieces, then closes the stream (cleanly: the answer is whole).
// No header the caller sent its own listener crosses (its local token
// stays on its host), and the owner's key or token is added on the owner,
// after the stream: neither is ever in a frame.
// The two types, declared in dundpeer's registry.
var (
	ReqList    = dundpeer.NewRequest[struct{}, []listed]("share.list", dundpeer.ClassWork, dundpeer.ReplyCached)
	StreamHTTP = dundpeer.NewStream[callHead]("share.http",
		dundpeer.Msg{Name: "H: the owner's status and headers (JSON), first", Type: reflect.TypeFor[respHead]()},
		dundpeer.Msg{Name: "B: a piece of a body, either way", Type: reflect.TypeFor[[]byte]()},
		dundpeer.Msg{Name: "E: the caller's body is over"})
)

const (
	tagHead = 'H'
	tagBody = 'B'
	tagEnd  = 'E'

	// chunk is the most body one message carries.
	chunk = 64 << 10
	// maxRequest bounds a request's body (images in a chat ride in it).
	maxRequest = 64 << 20
)

// callHead is a share.http stream's head.
type callHead struct {
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Method string            `json:"method"`
	Path   string            `json:"path"` // below the offer's root: /chat/completions, "" for an MCP endpoint
	Query  string            `json:"query,omitempty"`
	Header map[string]string `json:"header,omitempty"`
	// ZDR: the calling session asks for zero data retention.
	ZDR bool `json:"zdr,omitempty"`
}

// respHead is the owner's answer's status and headers.
type respHead struct {
	Status int               `json:"status"`
	Header map[string]string `json:"header,omitempty"`
}

// listed is one offer in share.list's answer: its terms (not who else it
// is offered to) and the asker's use of it today.
type listed struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Models []string `json:"models,omitempty"`
	CapUSD float64  `json:"capUSD,omitempty"`
	// ZDR (provider): the owner honours zero data retention on it
	// (ZDRTerms.How set), as an older user reads it; the terms say how,
	// the per-model marks and the blessings.
	ZDR bool `json:"zdr,omitempty"`
	ZDRTerms
	Today Use `json:"today"`
}

// The headers that cross, each way.
var (
	reqHeaders  = []string{"Content-Type", "Accept", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id"}
	respHeaders = []string{"Content-Type", "Mcp-Session-Id", "Retry-After", "Cache-Control"}
)

func pick(get func(string) string, names []string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		if v := get(n); v != "" {
			out[n] = v
		}
	}
	return out
}

func writeTagged(s *dundpeer.Stream, tag byte, b []byte) error {
	m := make([]byte, 0, len(b)+1)
	m = append(m, tag)
	return s.Write(append(m, b...))
}

func writeJSONTagged(s *dundpeer.Stream, tag byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeTagged(s, tag, b)
}

// sendBody sends r as 'B' pieces, then 'E'.
func sendBody(s *dundpeer.Stream, r io.Reader) error {
	if r != nil {
		buf := make([]byte, chunk)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				if werr := writeTagged(s, tagBody, buf[:n]); werr != nil {
					return werr
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
		}
	}
	return writeTagged(s, tagEnd, nil)
}

// readBody reads 'B' pieces up to 'E', at most max bytes.
func readBody(s *dundpeer.Stream, max int) ([]byte, error) {
	var out []byte
	for {
		m, err := s.Read()
		if err != nil {
			return nil, err
		}
		if len(m) == 0 {
			return nil, errors.New("an empty stream message")
		}
		switch m[0] {
		case tagBody:
			if len(out)+len(m)-1 > max {
				return nil, fmt.Errorf("a request over %d bytes", max)
			}
			out = append(out, m[1:]...)
		case tagEnd:
			return out, nil
		default:
			return nil, fmt.Errorf("a stream message tagged %q in a request", m[0])
		}
	}
}
