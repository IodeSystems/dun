package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// Reader calls tool on the same server, for a draft's version now: the
// result's structured content (nil none) and its texts.
type Reader func(ctx context.Context, tool string, args map[string]any) (structured json.RawMessage, texts []string, err error)

// Gate is the publish gate: the rules, and the store of approvals.
type Gate struct {
	Rules Rules
	Store *Store
}

// Refusal is a gated call refused: what the agent is told, as the tool's
// error.
type Refusal struct{ Msg string }

func (r *Refusal) Error() string { return r.Msg }

// IsRefusal: err is the gate's refusal.
func IsRefusal(err error) bool {
	var r *Refusal
	return errors.As(err, &r)
}

// makeOne is how to make an outbox item, as a refusal says it.
const makeOne = "Make an outbox item in your plan: a step [!] with reason:, blocked by: you, outbox: text (to:, in reply to:, why:, the text as the step's first fenced block) " +
	"or outbox: draft (link:, version:, to:, why:; make the draft first: drafts are not gated). The person approves it, and you are told its id: pass it as the " + Arg + " argument of this call, with exactly what was approved."

// Check is a call of tool on server with args, at the gate (marks: the
// server entry's outbox marks; read reads a draft's version on that
// server). The arguments to send on (the item's id taken out), and done,
// which the caller calls once the call has gone (sent: it did, without a
// tool error), so an approval publishes once; or the refusal (*Refusal),
// or an error reading a draft's version.
func (g *Gate) Check(ctx context.Context, server, tool string, args map[string]any, marks Marked, read Reader) (map[string]any, func(sent bool), error) {
	fwd := maps.Clone(args)
	if fwd == nil {
		fwd = map[string]any{}
	}
	raw, carried := fwd[Arg]
	delete(fwd, Arg)
	id, _ := raw.(string)
	id = strings.TrimSpace(id)
	none := func(bool) {}
	rule, gated := g.Rules.Find(server, tool, fwd, marks)
	if !gated {
		return fwd, none, nil
	}
	if !carried || id == "" {
		return nil, nil, &Refusal{fmt.Sprintf("outbox: %s on %s publishes as the person, and this call carries no approved outbox item, so it was not sent. %s", tool, server, makeOne)}
	}
	if g.Store == nil {
		return nil, nil, &Refusal{"outbox: this gateway keeps no approvals (it has no home), so nothing that publishes as the person can go out through it"}
	}
	a, done, err := g.Store.take(id)
	if errors.Is(err, ErrUnknown) {
		return nil, nil, &Refusal{fmt.Sprintf("outbox: %s is not an approved outbox item, so %s was not sent. Only the person approves an item, in the desk's Outbox. %s", id, tool, makeOne)}
	}
	if err != nil {
		return nil, nil, &Refusal{"outbox: " + err.Error()}
	}
	refuse := func(format string, v ...any) (map[string]any, func(bool), error) {
		done(false)
		return nil, nil, &Refusal{fmt.Sprintf("outbox: "+format, v...)}
	}
	switch a.Mode {
	case "text":
		if !textMatches(rule, fwd, a.Text) {
			rev := "as the owner wrote it"
			if a.Rev > 0 {
				rev = fmt.Sprintf("revision %d, the person's edit", a.Rev)
			}
			return refuse("the call's text is not outbox item %s's approved text (%s), so %s was not sent. Send the approved text word for word, or make a new outbox item for different words.", id, rev, tool)
		}
	case "draft":
		if rule.Link != "" {
			l, ok := fill(rule.Link, fwd)
			if !ok || !strings.Contains(a.Link, l) {
				return refuse("the call is not on outbox item %s's draft (%s), so %s was not sent.", id, a.Link, tool)
			}
		}
		switch {
		case rule.VersionArg != "":
			if v, ok := fwd[rule.VersionArg]; ok && !SameVersion(a.Version, fmt.Sprint(v)) {
				return refuse("the call names version %v, and outbox item %s approved version %s, so %s was not sent. A newer draft is a new outbox item.", v, id, a.Version, tool)
			}
			fwd[rule.VersionArg] = a.Version
		case len(rule.Read) > 0:
			now, err := readVersion(ctx, rule.Read, fwd, read)
			if err != nil {
				done(false)
				return nil, nil, &Refusal{fmt.Sprintf("outbox: the draft's version could not be read (%v), so %s was not sent: try again, or publish its text as an outbox: text item", err, tool)}
			}
			if !SameVersion(a.Version, now) {
				return refuse("the draft is at version %s now, and outbox item %s approved version %s, so %s was not sent. The draft changed after the approval: make a new outbox item for this version.", now, id, a.Version, tool)
			}
		default:
			return refuse("%s cannot show here which version of a draft it publishes, so outbox item %s (a draft) cannot be checked against it. Publish the draft's text as an outbox: text item instead.", tool, id)
		}
	default:
		return refuse("outbox item %s has no mode the gate knows (%q)", id, a.Mode)
	}
	return fwd, done, nil
}

// textMatches: the call's text is the approved one: rule's text argument,
// else any string argument.
func textMatches(r Rule, args map[string]any, want string) bool {
	if r.Text != "" {
		if s, ok := args[r.Text].(string); ok {
			return Same(s, want)
		}
	}
	for _, v := range args {
		if s, ok := v.(string); ok && Same(s, want) {
			return true
		}
	}
	return false
}

// SameVersion: two versions name the same one: equal, or a short sha
// (7 characters or more) the start of the other.
func SameVersion(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if len(a) >= 7 && len(b) >= 7 {
		return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
	}
	return false
}

// readVersion is a draft's version now, by the first of rs that answers.
func readVersion(ctx context.Context, rs []Read, args map[string]any, read Reader) (string, error) {
	if read == nil {
		return "", errors.New("nothing reads this server here")
	}
	var errs []error
	for _, r := range rs {
		ra := map[string]any{}
		ok := true
		for k, t := range r.Args {
			v, filled := fill(t, args)
			if !filled {
				ok = false
				break
			}
			ra[k] = v
			if n, isNum := args[strings.Trim(t, "{}")]; isNum && t == "{"+strings.Trim(t, "{}")+"}" {
				ra[k] = n // a number stays a number
			}
		}
		if !ok {
			continue
		}
		st, texts, err := read(ctx, r.Tool, ra)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Tool, err))
			continue
		}
		v, err := pathValue(st, texts, r.Path)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Tool, err))
			continue
		}
		if r.Hash {
			v = Hash(v)
		}
		return v, nil
	}
	if len(errs) == 0 {
		return "", errors.New("the call does not name the draft")
	}
	return "", errors.Join(errs...)
}

// pathValue is the value at a dotted path in a tool's result: its
// structured content, else each text read as JSON.
func pathValue(st json.RawMessage, texts []string, path string) (string, error) {
	docs := []json.RawMessage{}
	if len(st) > 0 {
		docs = append(docs, st)
	}
	for _, t := range texts {
		docs = append(docs, json.RawMessage(t))
	}
	for _, d := range docs {
		var v any
		if json.Unmarshal(d, &v) != nil {
			continue
		}
		for _, k := range strings.Split(path, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				v = nil
				break
			}
			v = m[k]
		}
		switch x := v.(type) {
		case nil:
		case string:
			return x, nil
		case float64:
			return fmt.Sprint(x), nil
		default:
			b, _ := json.Marshal(x)
			return string(b), nil
		}
	}
	return "", fmt.Errorf("no %s in its answer", path)
}
