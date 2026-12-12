// Package dundask asks a running dund to move to a new build at its next
// quiet moment: the one exchange the TUI's daily check, dun update and
// dun-acp (installing a release over a dun it found) all make once a new
// binary is in place. It is small on purpose: dun-acp links it without the
// TUI.
package dundask

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Wait bounds each answer dund gives.
var Wait = 10 * time.Second

// Upgrade asks the dund listening at sock, when it coordinates upgrades
// (HelloReply.Coordinated and Upgradable), to move to exe (build ver) once
// nothing is busy. client is the asker's build, for dund's Hello. It never
// starts dund: one that is not running starts on the new file anyway. It
// reports whether dund took the request.
func Upgrade(sock, exe, ver, client string) bool {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	ev, err := call(c, sc, "ask1", &proto.Hello{Version: client})
	if err != nil {
		return false
	}
	r, ok := ev.Payload.(*proto.HelloReply)
	if !ok || !r.Coordinated || !r.Upgradable {
		return false
	}
	_, err = call(c, sc, "ask2", &proto.Upgrade{Exe: exe, Version: ver})
	return err == nil
}

// call sends one command and reads until the event that answers it.
func call(c net.Conn, sc *bufio.Scanner, cid string, payload any) (proto.Event, error) {
	if err := json.NewEncoder(c).Encode(proto.NewCommand(cid, payload)); err != nil {
		return proto.Event{}, err
	}
	_ = c.SetReadDeadline(time.Now().Add(Wait))
	defer c.SetReadDeadline(time.Time{})
	for sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		ack, isAck := ev.Payload.(*proto.Ack)
		if ev.Re == cid {
			if isAck && ack.Error != "" {
				return ev, errors.New(ack.Error)
			}
			return ev, nil
		}
		if isAck && ev.Re == "" && ack.Error != "" { // dund saying why it hangs up
			return ev, errors.New(ack.Error)
		}
	}
	if err := sc.Err(); err != nil {
		return proto.Event{}, err
	}
	return proto.Event{}, errors.New("dund closed the connection")
}
