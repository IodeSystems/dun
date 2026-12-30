package acpgw

import (
	"encoding/json"

	"github.com/iodesystems/dun/proto"
)

// A session id made on the device (proto/sessionid.go; docs/product.md
// tenet 9 "Instant"): the desk names a new chat as the person asks for it
// and opens its screen at once; its session/new carries the id in
// _meta.dun.id. The gateway checks its shape and refuses one it already
// holds (a session, or a log), then forwards the request: dun's bridge
// starts the session under the id (dund's CreateNamed), and an agent that
// names its own sessions is known to desks by the device's id anyway
// (deviceSid: the agent's id is the session's agentID, as deskSid does
// for an id two sessions share).

// codeSessionTaken refuses a session/new whose device-made id is taken
// (the bridge's too, internal/acp): the desk loads that session instead.
const codeSessionTaken = -32053

// deviceSidOf is session/new m's _meta.dun.id, "" for none.
func deviceSidOf(m msg) string {
	var p struct {
		Meta struct {
			Dun struct {
				ID string `json:"id"`
			} `json:"dun"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	return p.Meta.Dun.ID
}

// checkDeviceSid answers a session/new whose device-made id is malformed
// or taken with an error, and reports whether m may go on. a.mu is held.
func (a *Agent) checkDeviceSid(c peer, m msg) bool {
	dev := deviceSidOf(m)
	if dev == "" {
		return true
	}
	if !proto.ValidDeviceSessionID(dev) {
		c.send(errorResponse(m.get("id"), codeInvalidParams, "_meta.dun.id "+dev+" is not a device-made session id"))
		return false
	}
	if s := a.sessions[dev]; (s != nil && (s.info != nil || s.restoring != nil)) || a.logs.exists(dev) {
		c.send(errorResponse(m.get("id"), codeSessionTaken, proto.ErrSessionTaken))
		return false
	}
	return true
}

// deviceSid is the id desks know p's new session as, the agent's id as:
// dev, the device's, when the session/new carried one, else deskSid's.
// a.mu is held.
func (a *Agent) deviceSid(p *process, as, dev string) string {
	if dev == "" || dev == as {
		return a.deskSid(p, as)
	}
	return a.aliasSid(p, as, dev)
}
