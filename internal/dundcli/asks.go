package dundcli

import (
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/iodesystems/dun/proto"
)

// The person's asks from a terminal client (the TUI's /asks): what waits
// on them, and their answer, on dund's socket as the gateway sends it
// (plan_list, plan_answer). The answer is the person's own: dund refuses
// one from inside a session (PlanAnswerFrom).

// PlanList is dund's asks and plans now.
func PlanList(sock string) (proto.PlanListing, error) {
	var l proto.PlanListing
	err := call(sock, "plan_list", &proto.PlanList{}, func(p any) bool {
		if x, ok := p.(*proto.PlanListing); ok {
			l = *x
			return true
		}
		return false
	})
	return l, err
}

// PlanAnswer sends the person's answer p; what dund sent the asker.
func PlanAnswer(sock string, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	var a proto.PlanAnswered
	err := call(sock, "plan_answer", &p, func(x any) bool {
		if y, ok := x.(*proto.PlanAnswered); ok {
			a = *y
			return true
		}
		return false
	})
	return a, err
}

// call sends payload as command id and reads events until got takes one
// (true) or dund refuses it.
func call(sock, id string, payload any, got func(any) bool) error {
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return errNoDund
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(proto.NewCommand(id, payload)); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second)) // an answer may start the session's engine
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return err
		}
		if ev.Re != id {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok {
			if a.Error != "" {
				return errors.New(a.Error)
			}
			continue
		}
		if got(ev.Payload) {
			return nil
		}
	}
}
