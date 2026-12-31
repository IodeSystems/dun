package pairing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sysorigin"
)

// A host shows the code (docs/relay.md "Either side shows the code",
// increment c): `dun-acp pair --relay URL` with no code waits on a slot,
// shows its link, and on the member's frame asks the person, then runs
// PairHost with the code the frame carries and the number.

// ErrNoPairFor is a relay before the slot: it takes no code from this host.
var ErrNoPairFor = errors.New("this relay can't take a code from this host. On the device already in, choose Add a host, then run dun-acp pair CODE --relay URL with the code it shows")

// ErrNotJoined is the person answering no to the join.
var ErrNotJoined = errors.New("not joined")

// ReverseUI is what the person sees and answers in a host's reverse join.
type ReverseUI struct {
	// Show is told each link to show: the first, and a new one each time
	// the slot dies unopened.
	Show func(link string)
	// Confirm asks "Join <system> at <origin>?"; false joins nothing.
	Confirm func(system, origin string) (bool, error)
	// Numbered is told the join number to type on the other device.
	Numbered func(n string)
}

// SlotDrop is the sealed frame's JSON (desk/src/shell/slot.ts SlotDrop).
type SlotDrop struct {
	Name   string `json:"name"`
	Origin string `json:"origin"`
	Link   string `json:"link"`
}

// errDropNotSystem is a drop whose origin is not a system's own address on
// this relay, or whose link is no code (the desk's checkDrop words).
var errDropNotSystem = errors.New("the other device sent a link that is not its system's address on this relay. Nothing was joined")

// PairFor reports whether the relay at relayURL takes a code from a new
// device or host (/relay/info pair_for).
func PairFor(ctx context.Context, relayURL string) (bool, error) {
	u, err := url.JoinPath(relayURL, "/relay/info")
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	c := http.Client{Timeout: 15 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return false, fmt.Errorf("relay %s: %w", relayURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	var info struct {
		PairFor bool `json:"pair_for"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return false, nil
	}
	return info.PairFor, nil
}

// CheckDrop is the desk's checkDrop (desk/src/shell/ShowCode.tsx): the
// origin is `<label>.<this relay's host>` at the relay's scheme, and the
// link is `#join=<code>`. It returns the origin and the code.
func CheckDrop(d SlotDrop, relayURL string) (string, Code, error) {
	o, err := url.Parse(d.Origin)
	if err != nil || o.Host == "" {
		return "", Code{}, errDropNotSystem
	}
	label, _, ok := sysorigin.Split(o.Host)
	want := ""
	if ok {
		want = systemAt(label, relayURL)
	}
	if want == "" || want != o.Scheme+"://"+strings.ToLower(o.Host) {
		return "", Code{}, errDropNotSystem
	}
	v, ok := strings.CutPrefix(d.Link, "#join=")
	if !ok || strings.Contains(v, "&") {
		return "", Code{}, errDropNotSystem
	}
	if dv, err := url.PathUnescape(v); err == nil {
		v = dv
	}
	c, err := ParseCode(v)
	if err != nil {
		return "", Code{}, errDropNotSystem
	}
	return want, c, nil
}

// systemAt is the desk's systemAt: the system's origin under the relay's
// apex (a system origin's host counts as its apex), "" for a relay at an
// IP address or another scheme than http and https.
func systemAt(label, relayURL string) string {
	u, err := url.Parse(relayURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	apex := host
	if _, _, ok := sysorigin.Split(host); ok {
		_, apex, _ = strings.Cut(host, ".")
	} else if net.ParseIP(strings.Trim(u.Hostname(), "[]")) != nil {
		return ""
	}
	return u.Scheme + "://" + label + "." + apex
}

// ReverseHost is `dun-acp pair --relay URL` with no code: it waits on a
// slot at relayURL and shows its link (a new one when the slot dies
// unopened), opens the member's frame, asks the person, then claims the
// code as PairHost, with the number. It returns the system's name.
func ReverseHost(ctx context.Context, relayURL, name string, h *acpsys.Host, ui ReverseUI) (string, error) {
	ok, err := PairFor(ctx, relayURL)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNoPairFor
	}
	var d SlotDrop
	for {
		w, err := WaitSlot(ctx, relayURL)
		if err != nil {
			return "", err
		}
		link, err := SlotLink(relayURL, w.Secret)
		if err != nil {
			_ = w.Close()
			return "", err
		}
		ui.Show(link)
		stop := context.AfterFunc(ctx, func() { _ = w.Close() })
		msg, rerr := w.Recv()
		stop()
		_ = w.Close()
		clear(w.Secret)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if rerr != nil {
			continue // the slot died unopened (expired, or the waiter lost): a new code
		}
		if err := json.Unmarshal(msg, &d); err != nil {
			return "", errDropNotSystem
		}
		break
	}
	origin, code, err := CheckDrop(d, relayURL)
	if err != nil {
		return "", err
	}
	yes, err := ui.Confirm(d.Name, origin)
	if err != nil {
		return "", err
	}
	if !yes {
		return "", ErrNotJoined
	}
	return PairHost(ctx, relayURL, code, name, h, ui.Numbered)
}
