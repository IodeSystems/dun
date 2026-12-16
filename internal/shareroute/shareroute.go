// Package shareroute is where this host's dund serves what other hosts
// share with it (docs/multi-host.md "Sharing providers and MCP servers"):
// the loopback address of its share listener and the local token that
// listener takes, in <dun home>/dund/share.json (0600). A leaf, so dun's
// config (a provider of kind peer) and the gateway (a host-provided MCP
// server) read it without linking dund.
//
// The token is this host's own: it lets a process here use the listener.
// It is never another host's key or token; those stay where they live.
package shareroute

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// File is share.json.
type File struct {
	// Addr is the listener's host:port on loopback.
	Addr string `json:"addr"`
	// Token is the bearer the listener takes.
	Token string `json:"token"`
}

// Path is share.json under the dun home.
func Path(dunHome string) string { return filepath.Join(dunHome, "dund", "share.json") }

// Load reads share.json; an error when dund has not written it (it is
// not running, or is a build without sharing).
func Load(dunHome string) (File, error) { return LoadPath(Path(dunHome)) }

// LoadPath reads the share.json at path.
func LoadPath(path string) (File, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, errors.New("dund is not running here, so nothing another host shares can be reached")
	}
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil || f.Addr == "" || f.Token == "" {
		return File{}, fmt.Errorf("%s: not a share listener's record", path)
	}
	return f, nil
}

// hostRE is a dund name (dundpeer's: a host label); nameRE a provider's
// name or an MCP server's id.
var (
	hostRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// Split reads "<host>:<name>" (desktop:corrallm, desktop:github); ok
// false when id is not a host-provided id.
func Split(id string) (host, name string, ok bool) {
	host, name, ok = strings.Cut(id, ":")
	if !ok || !hostRE.MatchString(host) || !nameRE.MatchString(name) {
		return "", "", false
	}
	return host, name, true
}

// ProviderURL is the OpenAI-compatible base URL (what a provider's url
// is, /v1 included) of host's provider name, reached through the share
// listener. zdr asks the owner for zero data retention on every call.
func (f File) ProviderURL(host, name string, zdr bool) string {
	p := "p"
	if zdr {
		p = "p-zdr"
	}
	return "http://" + f.Addr + "/" + p + "/" + url.PathEscape(host) + "/" + url.PathEscape(name)
}

// MCPURL is host's MCP server id, as a Streamable HTTP endpoint reached
// through the share listener.
func (f File) MCPURL(host, id string) string {
	return "http://" + f.Addr + "/m/" + url.PathEscape(host) + "/" + url.PathEscape(id)
}

// ControlURL is the listener's control API (the gateway's /shares).
func (f File) ControlURL(path string) string {
	return "http://" + f.Addr + "/share/" + strings.TrimPrefix(path, "/")
}
