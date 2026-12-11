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
