package plansvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/iodesystems/dun/proto"
)

// LiveOp is one desk operation (proto.PlanLive) on plan id's items, the
// one implementation the gateway runs for its own plans and dund for its
// sessions'. The person is the writer of every edit.
func LiveOp(ctx context.Context, l *Live, id string, q proto.PlanLive) (proto.PlanLived, error) {
	if l == nil {
		return proto.PlanLived{}, errors.New("this host runs no watches or artifacts")
	}
	js := func(v any, err error) (proto.PlanLived, error) {
		if err != nil {
			return proto.PlanLived{}, err
		}
		b, err := json.Marshal(v)
		return proto.PlanLived{JSON: b}, err
	}
	switch q.Op {
	case proto.LiveList:
		items := l.List(id)
		if items == nil {
			items = []LiveItem{}
		}
		return js(map[string]any{"items": items}, nil)
	case proto.LiveItem:
		return js(l.Item(id, q.Key))
	case proto.LiveFile:
		p, b, err := l.File(id, q.Key)
		if err != nil {
			return proto.PlanLived{}, err
		}
		return proto.PlanLived{Data: b, Name: p}, nil
	case proto.LivePoke:
		if _, err := l.Poke(ctx, id, q.Key, false); err != nil {
			return proto.PlanLived{}, err
		}
		return js(l.Item(id, q.Key))
	case proto.LiveRuns:
		runs, err := l.Runs(id, q.Key)
		return js(map[string]any{"runs": runs}, err)
	case proto.LiveRun:
		b, err := l.RunOutput(id, q.Key, q.N)
		if err != nil {
			return proto.PlanLived{}, fmt.Errorf("%w: run %d of %s is not kept", ErrNoItem, q.N, q.Key)
		}
		name := q.Key
		if it, err := l.Item(id, q.Key); err == nil && it.File != "" {
			name = it.File
		}
		return proto.PlanLived{Data: b, Name: name}, nil
	case proto.LiveScript:
		return js(l.Script(id, q.Key))
	case proto.LiveEditScript:
		if err := l.EditScript(ctx, id, q.Key, q.Text, "you"); err != nil {
			return proto.PlanLived{}, err
		}
		return js(l.Item(id, q.Key))
	case proto.LivePause:
		if err := l.Pause(id, q.Key, q.Paused); err != nil {
			return proto.PlanLived{}, err
		}
		return js(l.Item(id, q.Key))
	case proto.LiveRaw:
		if err := l.WriteRaw(id, q.Key, q.Text, q.Version, "you"); err != nil {
			return proto.PlanLived{}, err
		}
		return js(l.Item(id, q.Key))
	}
	return proto.PlanLived{}, fmt.Errorf("plan_live: no operation %q", q.Op)
}
