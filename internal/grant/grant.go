// Package grant is a session's grant (docs/notes/coordinators-and-asks.md
// "Increment 6, in steps": 6b; docs/security.md "Who enforces a grant"):
// what a session may do, as dund records it on the session's registry
// record and enforces it. A root's grant is the person's, read from its own
// engine flags (FromArgs). A spawned session's is Clamp(its spawner's
// grant, what the spawn asked), set at the spawn and clamped again against
// the spawner's grant at each start, so a spawner narrowed narrows its
// children at their next start. dund starts the engine on Flags(grant):
// the engine reads its limits from those flags only.
//
// A tool-name list is not a grant: bash reaches dunctl, mcpx and the file
// system, so a tool left out of a list is still reachable. The limits are
// the sandbox, the MCP server ids and the spawn right.
package grant

import (
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// AllServers in MCP grants every MCP server.
const AllServers = "*"

// Grant is what a session may do. Values are spelled as the engine's
// flags spell them, so Flags is a copy and FromArgs a read.
type Grant struct {
	// Sandbox is the sandbox's ref ("secure@v0.51"); "" none.
	Sandbox string `json:"sandbox,omitempty"`
	// Docker is --docker's value (the whole engine in the bundled image);
	// DockerNetwork --docker-network's ("false": no network). "" unset.
	Docker        string `json:"docker,omitempty"`
	DockerNetwork string `json:"docker_network,omitempty"`
	// MCP is the MCP server ids the session may run or share; AllServers
	// in it grants every one. Empty grants none.
	MCP []string `json:"mcp,omitempty"`
	// Data is --data's value: off, no_train, zdr; "" the default (zdr).
	Data string `json:"data,omitempty"`
	// Outbox is --outbox's value: on, off; "" the config's default.
	Outbox string `json:"outbox,omitempty"`
	// MaySpawn: the session may start sessions (plan spawn, delegate).
	MaySpawn bool `json:"may_spawn,omitempty"`
	// Person: the person set this grant on a spawned session (a sandbox
	// switch from their client). It is not clamped again at a start.
	Person bool `json:"person,omitempty"`
}

// Asked is what a spawn asks, before Clamp: the sandbox, the MCP server
// ids (nil: the spawner's), the data policy, the outbox, and no right to
// spawn.
type Asked = proto.SpawnGrant

// The engine flags a grant sets. FlagMCP and FlagNoSpawn are new in 6b:
// dund passes them at start and never writes them to the registry's
// args, which an older dund passes to an older engine.
const (
	FlagSandbox       = "--sandbox"
	FlagDocker        = "--docker"
	FlagDockerNetwork = "--docker-network"
	FlagData          = "--data"
	FlagOutbox        = "--outbox"
	FlagMCP           = "--mcp-servers"
	FlagNoSpawn       = "--no-spawn"
)

// confinement are the flags Flags writes and Without removes.
var confinement = []string{FlagSandbox, "--profile", FlagDocker, FlagDockerNetwork, FlagData, FlagOutbox, FlagMCP, FlagNoSpawn}

// takesValue says whether flag name's value may be its next argument.
// --docker-network is a bool flag: only --docker-network=false.
func takesValue(name string) bool {
	switch name {
	case FlagSandbox, "--profile", FlagDocker, FlagData, FlagOutbox, FlagMCP:
		return true
	}
	return false
}

// Root is a root's grant: every server, the right to spawn.
func Root() Grant { return Grant{MCP: []string{AllServers}, MaySpawn: true} }

// FromArgs is a root's grant from its engine flags: the person's. box is
// the sandbox when the flags name none (the one the session's meta keeps).
func FromArgs(args []string, box string) Grant {
	g := Root()
	switch p := flagOf(args, "--profile"); {
	case hasFlag(args, FlagSandbox):
		g.Sandbox = sandboxRef(flagOf(args, FlagSandbox))
	case sandbox.IsRef(p): // a sandbox on --profile: deprecated, its flag before 2026-12-17
		g.Sandbox = sandboxRef(p)
	default:
		g.Sandbox = sandboxRef(box)
	}
	g.Docker = flagOf(args, FlagDocker)
	g.DockerNetwork = flagOf(args, FlagDockerNetwork)
	g.Data = flagOf(args, FlagData)
	g.Outbox = flagOf(args, FlagOutbox)
	return g
}

// sandboxRef is ref as a stamp's ref ("" none, or one that does not
// resolve: checkArgs refused it at the create).
func sandboxRef(ref string) string {
	s, err := sandbox.Lookup(ref)
	if err != nil {
		return ""
	}
	return sandbox.Ref(s)
}

// Clamp is a spawned session's grant: what was asked, never looser than
// the spawner's on any field. clamped names each field asked looser and
// set to the spawner's, for the spawn's answer.
func Clamp(spawner Grant, asked Asked) (g Grant, clamped []string) {
	g = Grant{Docker: spawner.Docker, DockerNetwork: spawner.DockerNetwork}
	g.Sandbox = spawner.Sandbox
	if strings.TrimSpace(asked.Sandbox) != "" {
		sp, _ := sandbox.Lookup(spawner.Sandbox)
		want, err := sandbox.Lookup(asked.Sandbox)
		switch {
		case err != nil || sandbox.Loosens(sp, want):
			clamped = append(clamped, "sandbox "+asked.Sandbox+" would widen "+sandbox.Name(sp)+": "+sandbox.Name(sp))
		default:
			g.Sandbox = sandbox.Ref(want)
		}
	}
	g.MCP = slices.Clone(spawner.MCP)
	if asked.MCP != nil {
		g.MCP = nil
		for _, id := range asked.MCP {
			if Allows(spawner, id) {
				g.MCP = append(g.MCP, id)
			} else {
				clamped = append(clamped, "MCP server "+id+" is not the spawner's")
			}
		}
	}
	g.Data = spawner.Data
	if asked.Data != "" {
		sp, _ := datapolicy.Resolve(spawner.Data)
		want, err := datapolicy.Resolve(asked.Data)
		if err != nil {
			want = sp
		}
		if datapolicy.Looser(want, sp) {
			clamped = append(clamped, "data "+asked.Data+" would widen "+datapolicy.Name(sp))
		}
		g.Data = datapolicy.Name(datapolicy.Stricter(sp, want))
	}
	g.Outbox = spawner.Outbox
	switch on, ok := outbox.Parse(asked.Outbox); {
	case on:
		g.Outbox = "on"
	case ok && g.Outbox != "" && !isOff(g.Outbox):
		clamped = append(clamped, "outbox off would widen on")
	}
	g.MaySpawn = spawner.MaySpawn && !asked.NoSpawn
	return g, clamped
}

// isOff reports whether an outbox value is off.
func isOff(v string) bool {
	on, ok := outbox.Parse(v)
	return ok && !on
}

// Within is g clamped against spawner again: what a spawned session starts
// at, so a spawner narrowed since narrows it. A grant the person set is
// theirs (Person) and stays.
func Within(spawner, g Grant) Grant {
	if g.Person {
		return g
	}
	mcp := g.MCP
	switch {
	case slices.Contains(mcp, AllServers):
		mcp = nil // the spawner's, whatever it is now
	case mcp == nil:
		mcp = []string{} // none, still
	}
	out, _ := Clamp(spawner, Asked{Sandbox: orNone(g.Sandbox), MCP: mcp, Data: g.Data, Outbox: g.Outbox, NoSpawn: !g.MaySpawn})
	return out
}

// orNone is a grant's sandbox as asked: "" (none) asks none.
func orNone(ref string) string {
	if ref == "" {
		return sandbox.NoneName
	}
	return ref
}

// Allows reports whether g grants MCP server id.
func Allows(g Grant, id string) bool {
	return slices.Contains(g.MCP, AllServers) || slices.Contains(g.MCP, id)
}

// Flags are the engine flags that start a session at g. --sandbox is always
// written (none too), so the session's meta cannot keep a looser one.
func Flags(g Grant) []string {
	out := []string{FlagSandbox, orNone(g.Sandbox)}
	if g.Docker != "" {
		out = append(out, FlagDocker, g.Docker)
	}
	if g.DockerNetwork != "" {
		out = append(out, FlagDockerNetwork+"="+g.DockerNetwork)
	}
	if g.Data != "" {
		out = append(out, FlagData, g.Data)
	}
	if g.Outbox != "" {
		out = append(out, FlagOutbox, g.Outbox)
	}
	if !slices.Contains(g.MCP, AllServers) {
		out = append(out, FlagMCP+"="+strings.Join(g.MCP, ","))
	}
	if !g.MaySpawn {
		out = append(out, FlagNoSpawn)
	}
	return out
}

// LegacyFlags are Flags without the flags new in 6b: what the registry's
// args keep, so an older dund starts the session as this one does.
// Rollback (6g): read by a dund of v0.26.x, which reads no Grant (a
// downgrade). The args' copy of the confinement goes after v0.27.x.
func LegacyFlags(g Grant) []string {
	return Without(Flags(g), FlagMCP, FlagNoSpawn)
}

// Without is args with the grant's flags taken out (each spelling, its
// value with it); names, when given, only those.
func Without(args []string, names ...string) []string {
	if len(names) == 0 {
		names = confinement
	}
	var out []string
	for i := 0; i < len(args); i++ {
		name, _, eq := strings.Cut(args[i], "=")
		if !slices.Contains(names, name) {
			out = append(out, args[i])
			continue
		}
		if !eq && takesValue(name) && i+1 < len(args) {
			i++
		}
	}
	return out
}

// Servers is a --mcp-servers value as ids (nil: the flag was not given,
// every server).
func Servers(flag string, given bool) []string {
	if !given {
		return nil
	}
	ids := []string{}
	for _, id := range strings.Split(flag, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// flagOf is flag name's value in args ("" none): --name v or --name=v.
func flagOf(args []string, name string) string {
	v := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && takesValue(name) && i+1 < len(args):
			v = args[i+1]
			i++
		case strings.HasPrefix(args[i], name+"="):
			v = strings.TrimPrefix(args[i], name+"=")
		}
	}
	return v
}

func hasFlag(args []string, name string) bool {
	for _, a := range args {
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}
