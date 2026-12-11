// Package acpgw is dun-acp's gateway: an ACP client to the agents on its
// host (over stdio) and an ACP agent to the desks that connect to it (over
// the remote transport RFD's WebSocket). Sessions belong to the gateway,
// not to a connection, so they outlive the browser. Design:
// docs/dun-acp.md.
package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// RFDRevision is the revision of the Streamable HTTP & WebSocket transport
// RFD (agentclientprotocol.com/rfds/streamable-http-websocket-transport)
// this gateway implements. dun-acp follows the RFD's latest revision
// (Carl 2026-12-10); /agents says which one this is.
const RFDRevision = "2026-10-30"

// AgentConfig is one agent, in the shape editors use for agent_servers.
type AgentConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Process is "session" (unset: one process per session, with that
	// session's environment) or "shared" (one process for every session,
	// as before; an env or arg instructions route then carries none).
	Process string `json:"process,omitempty"`
	// IdleMinutes is how long a session's process may sit with nothing
	// going on before it is stopped (it comes back on the session's next
	// use): 0 is DefaultIdleMinutes, below 0 never.
	IdleMinutes int `json:"idle_minutes,omitempty"`
	// Instructions is how the session's instructions (the mcpx note and
	// the person's rules) reach the model (procenv.go); nil: the ACP
	// systemPrompt field when the agent says it takes it, else a prefix
	// on the first prompt.
	Instructions *InstructionsRoute `json:"instructions,omitempty"`
	// Dun marks dun itself (nil: when its initialize names it "dun"): it
	// gets no mcpx note and only the session scope's servers.
	Dun *bool `json:"dun,omitempty"`
}

// The process modes.
const (
	ProcessSession = "session"
	ProcessShared  = "shared"
)

// DefaultIdleMinutes is how long an idle session's process runs on.
const DefaultIdleMinutes = 30

// InstructionsRoute is how an agent takes text for its system prompt.
// Routes: "param" (ACP's session/new and session/load systemPrompt,
// {mode, content}), "meta" (a key of _meta in them), "arg" (arguments to
// the agent's command), "env" (a variable of its environment), "prompt" (a
// prefix on the session's first prompt, and again after a reload or a
// rebuild) and "none". In Args and Value, {text} is the text, {json} the
// text as a JSON string, {file} a file holding it and {dir} that file's
// folder.
type InstructionsRoute struct {
	Route string   `json:"route"`
	Key   string   `json:"key,omitempty"`  // meta: a dotted path in _meta ("systemPrompt.append"); param: the field (default systemPrompt)
	Mode  string   `json:"mode,omitempty"` // param: append (default) or override
	Args  []string `json:"args,omitempty"` // arg
	Name  string   `json:"name,omitempty"` // env: the variable
	Value string   `json:"value,omitempty"`
	File  string   `json:"file,omitempty"` // the file's name for {file} and {dir} (default instructions.md)
}

// Config is the agents file: ~/.config/dun-acp/agents.json.
type Config struct {
	Agents map[string]AgentConfig `json:"agent_servers"`
}

var agentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// DefaultDir is where dun-acp keeps its files: $DUN_ACP_HOME, else
// $XDG_CONFIG_HOME/dun-acp, else ~/.config/dun-acp.
func DefaultDir() (string, error) {
	if d := os.Getenv("DUN_ACP_HOME"); d != "" {
		return d, nil
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "dun-acp"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".config", "dun-acp"), nil
}

// LoadConfig reads path. A missing file is an empty config, not an error:
// a gateway with no agents still serves the desk.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Config{Agents: map[string]AgentConfig{}}, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.Agents == nil {
		c.Agents = map[string]AgentConfig{}
	}
	for name, a := range c.Agents {
		if !agentName.MatchString(name) {
			return c, fmt.Errorf("%s: agent name %q: letters, digits, '.', '_' and '-', up to 64", path, name)
		}
		if a.Command == "" {
			return c, fmt.Errorf("%s: agent %q has no command", path, name)
		}
		if a.Process != "" && a.Process != ProcessSession && a.Process != ProcessShared {
			return c, fmt.Errorf("%s: agent %q: process %q: session or shared", path, name, a.Process)
		}
		if r := a.Instructions; r != nil {
			switch r.Route {
			case "param", "meta", "arg", "env", "prompt", "none":
			default:
				return c, fmt.Errorf("%s: agent %q: instructions route %q: param, meta, arg, env, prompt or none", path, name, r.Route)
			}
		}
	}
	return c, nil
}

// Names is the agents' names, sorted.
func (c Config) Names() []string {
	out := make([]string, 0, len(c.Agents))
	for n := range c.Agents {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
