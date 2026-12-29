package grant

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/sandbox"
)

func ref(t *testing.T, name string) string {
	t.Helper()
	s, err := sandbox.Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox.Ref(s)
}

// A root's grant is its flags': the sandbox (a deprecated --profile
// sandbox too, else the meta's), docker, data, outbox, every server, the
// spawn right.
func TestFromArgs(t *testing.T) {
	g := FromArgs([]string{"--sandbox", "secure", "--docker=img", "--docker-network=false", "--data", "off", "--outbox", "on", "--model", "m"}, "")
	want := Grant{Sandbox: ref(t, "secure"), Docker: "img", DockerNetwork: "false", Data: "off", Outbox: "on", MCP: []string{AllServers}, MaySpawn: true}
	if !equal(g, want) {
		t.Fatalf("%+v", g)
	}
	if g := FromArgs([]string{"--profile", "paranoid"}, "secure"); g.Sandbox != ref(t, "paranoid") {
		t.Fatalf("--profile: %+v", g)
	}
	if g := FromArgs(nil, "secure"); g.Sandbox != ref(t, "secure") {
		t.Fatalf("the meta's: %+v", g)
	}
	if g := FromArgs([]string{"--sandbox", "none"}, "secure"); g.Sandbox != "" {
		t.Fatalf("none given: %+v", g)
	}
}

func equal(a, b Grant) bool {
	return a.Sandbox == b.Sandbox && a.Docker == b.Docker && a.DockerNetwork == b.DockerNetwork && slices.Equal(a.MCP, b.MCP) &&
		a.Data == b.Data && a.Outbox == b.Outbox && a.MaySpawn == b.MaySpawn && a.Person == b.Person
}

// Clamp never loosens a field: a looser ask gets the spawner's and is
// named; a stricter one is kept.
func TestClamp(t *testing.T) {
	sp := Grant{Sandbox: ref(t, "balanced"), Docker: "img", MCP: []string{"a", "b"}, Data: "no_train", Outbox: "on", MaySpawn: true}
	g, clamped := Clamp(sp, Asked{Sandbox: "open", MCP: []string{"a", "c"}, Data: "off", Outbox: "off"})
	if g.Sandbox != sp.Sandbox || !slices.Equal(g.MCP, []string{"a"}) || g.Data != "no_train" || g.Outbox != "on" || g.Docker != "img" || !g.MaySpawn {
		t.Fatalf("%+v", g)
	}
	if len(clamped) != 4 || !strings.Contains(clamped[0], "sandbox open") || !strings.Contains(clamped[1], "MCP server c") {
		t.Fatalf("clamped %q", clamped)
	}
	g, clamped = Clamp(sp, Asked{Sandbox: "paranoid", Data: "zdr", NoSpawn: true})
	if g.Sandbox != ref(t, "paranoid") || g.Data != "zdr" || g.MaySpawn || !slices.Equal(g.MCP, sp.MCP) || len(clamped) != 0 {
		t.Fatalf("stricter: %+v %q", g, clamped)
	}
	if g, _ := Clamp(Grant{MCP: []string{AllServers}}, Asked{MCP: []string{"x"}}); !slices.Equal(g.MCP, []string{"x"}) || g.MaySpawn {
		t.Fatalf("from every server, and a spawner with no spawn right: %+v", g)
	}
}

// Within clamps a child again against its spawner now; a grant the person
// set stays theirs.
func TestWithin(t *testing.T) {
	child, _ := Clamp(Root(), Asked{Sandbox: "balanced"})
	if !slices.Equal(child.MCP, []string{AllServers}) {
		t.Fatalf("%+v", child)
	}
	narrowed := Grant{Sandbox: ref(t, "secure"), MCP: []string{"a"}, MaySpawn: false}
	g := Within(narrowed, child)
	if g.Sandbox != ref(t, "secure") || !slices.Equal(g.MCP, []string{"a"}) || g.MaySpawn {
		t.Fatalf("%+v", g)
	}
	none := Grant{Sandbox: ref(t, "balanced"), MaySpawn: true}
	if g := Within(Root(), none); len(g.MCP) != 0 {
		t.Fatalf("no servers stays none: %+v", g)
	}
	person := child
	person.Sandbox, person.Person = "", true
	if g := Within(narrowed, person); g.Sandbox != "" {
		t.Fatalf("the person's: %+v", g)
	}
}

// Flags write the grant; Without takes every spelling out; LegacyFlags
// leave out what an older engine refuses.
func TestFlags(t *testing.T) {
	g := Grant{Sandbox: ref(t, "secure"), Docker: "img", DockerNetwork: "false", MCP: []string{"a", "b"}, Data: "zdr", Outbox: "on"}
	f := Flags(g)
	want := []string{"--sandbox", ref(t, "secure"), "--docker", "img", "--docker-network=false", "--data", "zdr", "--outbox", "on", "--mcp-servers=a,b", "--no-spawn"}
	if !slices.Equal(f, want) {
		t.Fatalf("%q", f)
	}
	if l := LegacyFlags(g); !slices.Equal(l, want[:9]) {
		t.Fatalf("legacy %q", l)
	}
	if f := Flags(Root()); !slices.Equal(f, []string{"--sandbox", "none"}) {
		t.Fatalf("root %q", f)
	}
	args := append([]string{"--model", "m", "--worktree"}, f...)
	args = append(args, "--profile=secure", "--data=off")
	if w := Without(args); !slices.Equal(w, []string{"--model", "m", "--worktree"}) {
		t.Fatalf("without %q", w)
	}
	if s := Servers("a, b,", true); !slices.Equal(s, []string{"a", "b"}) || Servers("", false) != nil || Servers("", true) == nil {
		t.Fatalf("servers %q", s)
	}
}
