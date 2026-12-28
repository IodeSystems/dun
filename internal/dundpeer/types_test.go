package dundpeer

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The tests' own peer types. They are declared in this package's test
// binary only: internal/dundpeer/peerschema's snapshot does not see them.
var (
	testEcho  = NewRequest[string, string]("test.echo", ClassWork, ReplyCached)
	testBlock = NewRequest[struct{}, struct{}]("test.block", ClassWork, ReplyCached)
	testSlow  = NewRequest[string, string]("test.slow", ClassWork, ReplyCached)
	// testUnserved is a type no test dund serves.
	testUnserved = NewRequest[struct{}, struct{}]("session.list", ClassWork, ReplyCached)

	testEchoStream = NewStream[json.RawMessage]("echo", Msg{Name: "bytes", Type: reflect.TypeFor[[]byte]()})
	testNope       = NewStream[json.RawMessage]("nope")

	// echoHandler answers test.echo with its body.
	echoHandler = testEcho.Handler(func(_ context.Context, _ *Link, s string) (string, error) { return s, nil })
)

// A type's class and rule are the registry's; a name it lacks is work, its
// reply cached; a name declared twice panics.
func TestRegistryPolicy(t *testing.T) {
	for _, x := range []struct {
		name   string
		class  Class
		resend Resend
	}{
		{"peer.hello", ClassHello, RunsAgain},
		{"peer.ping", ClassControl, RunsAgain},
		{"peer.list", ClassControl, RunsAgain},
		{"fwd.open", ClassControl, ReplyCached},
		{"st.open", ClassControl, ReplyCached},
		{"test.echo", ClassWork, ReplyCached},
		{"echo", ClassWork, ReplyCached}, // a stream type is no request
		{"no.such", ClassWork, ReplyCached},
	} {
		if c, r := policy(x.name); c != x.class || r != x.resend {
			t.Errorf("%s: %s, %s; want %s, %s", x.name, c, r, x.class, x.resend)
		}
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), `"peer.ping" is declared twice`) {
			t.Fatalf("a second peer.ping: %v", r)
		}
	}()
	NewRequest[struct{}, struct{}]("peer.ping", ClassWork, ReplyCached)
}
