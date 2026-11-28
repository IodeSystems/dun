package serve

import (
	"context"
	"errors"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

func TestPointer(t *testing.T) {
	for in, want := range map[string]string{
		"$": "", "$.a": "/a", "$.a.b": "/a/b", "$[0]": "/0", "$.a[2].b": "/a/2/b",
		`$["a b"]`: "/a b", `$["x/y"]`: "/x~1y", `$["q\"r"].s`: `/q"r/s`,
		`$.r["x y"][2]`: "/r/x y/2",
	} {
		if got := Pointer(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestClassify(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		err  error
		code string
	}{
		{errors.New("mcp call x: bad arguments (code -32602)"), protocol.CodeInvalidArgs},
		{errors.New("mcp call x: boom (code -32603)"), protocol.CodeUpstream},
		{context.DeadlineExceeded, protocol.CodeTimeout},
		{errors.New("transport closed"), protocol.CodeUnavailable},
		{NeedsLogin("jira", ""), protocol.CodeNeedsLogin},
	} {
		var pe *protocol.Error
		if !errors.As(classify(ctx, c.err), &pe) || pe.Code != c.code {
			t.Errorf("%v: %+v", c.err, pe)
		}
	}
}
