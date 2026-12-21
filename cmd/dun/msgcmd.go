package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	ctlpkg "github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

// `dun msg`: dun↔dun messaging from a shell (USER 2026-11-04). Sessions
// talk with dun_list and dun_msg; this lets a script, a person or another
// agent join in, through dund (proto/msg.go, internal/dund/mailbox.go).

const msgHelp = `dun msg — message dun sessions, and listen for messages, from a shell

  dun msg --who                       who a message can go to: your live
                                      sessions and the listeners
  dun msg --name <name>               listen as <name>: prints token=<token>,
                                      then each message sent to <name>, until
                                      it is stopped; the name and the token end
                                      with it. A name in use is refused.
  dun msg [--as-token=<token>] [--no-wake] <to> <message...>
                                      send to a session (its name from --who,
                                      or its id) or a listener; with a token,
                                      as that listener's name, else as "cli".
                                      <message> "-" reads it from stdin. An
                                      idle session is woken unless --no-wake.

What a listener prints, one message at a time:

  FROM>MESSAGE                        a message of one line
  FROM><h>                            a message of several lines: its lines,
  ...                                 then </h> alone on a line; h is a hash
  </h>                                of the message, so no line of it is </h>

In a session dun-acp runs (any agent's), --who and sending go through the
session's own socket ($DUN_CTL, with $DUN_SESSION_TOKEN): the namespace is
then the gateway's sessions and dund's, and a message is sent as that
session.

Sessions see listeners in dun_list and reach them with dun_msg; a reply
from a session comes FROM its name. A dund restart (an upgrade) does not
end a listener: it listens again when dund is back (for up to 10 minutes),
with the same token, and no message is lost or printed twice. Messages
wait (up to 200, for up to 24 hours) while a listener is slow to read or
away; a name dund kept across a restart ends if its listener has not come
back within an hour.

  -h, --help                          this text
`

func msgCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var who, noWake bool
	var name, token string
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() (string, bool) {
			if _, v, ok := strings.Cut(a, "="); ok {
				return v, true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(stdout, msgHelp)
			return 0
		case a == "--who":
			who = true
		case a == "--no-wake":
			noWake = true
		case a == "--name" || strings.HasPrefix(a, "--name="):
			v, ok := val()
			if !ok {
				fmt.Fprintln(stderr, "dun msg: --name needs a name")
				return 2
			}
			name = v
		case a == "--as-token" || strings.HasPrefix(a, "--as-token="):
			v, ok := val()
			if !ok {
				fmt.Fprintln(stderr, "dun msg: --as-token needs a token")
				return 2
			}
			token = v
		case a == "--":
			rest = append(rest, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "--"):
			fmt.Fprintf(stderr, "dun msg: no flag %s\n\n%s", a, msgHelp)
			return 2
		default:
			rest = append(rest, a)
		}
	}
	var err error
	switch {
	case who:
		err = msgWho(stdout)
	case name != "":
		err = msgListen(name, stdout, stderr)
	case len(rest) >= 2:
		text := strings.Join(rest[1:], " ")
		if text == "-" {
			b, rerr := io.ReadAll(stdin)
			if rerr != nil {
				err = rerr
				break
			}
			text = strings.TrimRight(string(b), "\n")
		}
		err = msgSend(proto.MsgSend{Token: token, To: rest[0], Text: text, NoWake: noWake}, stdout)
	default:
		fmt.Fprint(stderr, msgHelp)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "dun msg:", err)
		return 1
	}
	return 0
}

// msgConn is a connection to dund for one dun msg.
type msgConn struct {
	enc *json.Encoder
	dec *json.Decoder
	c   io.Closer
}

func dialMsg() (*msgConn, error) {
	c, err := tui.DialDund()
	if err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	return &msgConn{enc: json.NewEncoder(c), dec: json.NewDecoder(c), c: c}, nil
}

// ask sends cmd and returns dund's answer to it; an ack's error is the error.
func (m *msgConn) ask(cmd proto.Command) (proto.Event, error) {
	if err := m.enc.Encode(cmd); err != nil {
		return proto.Event{}, err
	}
	for {
		var ev proto.Event
		if err := m.dec.Decode(&ev); err != nil {
			return ev, err
		}
		if ev.Re != cmd.CID {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			return ev, refused{errors.New(a.Error)}
		}
		return ev, nil
	}
}

// msgCtl calls method on the session's socket ($DUN_CTL) when it answers
// msg.* (dun-acp's mcpx socket, internal/acpgw/msg.go); ok false: it does
// not (a dun session's own, or none), and dund is asked as before.
func msgCtl(method string, params, out any) (ok bool, err error) {
	sock, tok := os.Getenv("DUN_CTL"), os.Getenv("DUN_SESSION_TOKEN")
	if sock == "" || tok == "" {
		return false, nil
	}
	raw, _ := json.Marshal(params)
	rep, err := ctlpkg.Call(context.Background(), sock, ctlpkg.Request{ID: 1, Method: method, Token: tok, Params: raw})
	if err != nil {
		return false, nil
	}
	if rep.Error != nil {
		if rep.Error.Code == ctlpkg.CodeBadRequest && strings.HasPrefix(rep.Error.Message, "unknown method") {
			return false, nil
		}
		return true, errors.New(rep.Error.Message)
	}
	return true, json.Unmarshal(rep.Result, out)
}

// ctlWho is msg.who's answer.
type ctlWho struct {
	Sessions []struct {
		Name, ID, Agent, Workspace, State, Task string
		You                                     bool
	} `json:"sessions"`
}

func msgWho(w io.Writer) error {
	var cw ctlWho
	if ok, err := msgCtl("msg.who", struct{}{}, &cw); ok {
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, s := range cw.Sessions {
			you := ""
			if s.You {
				you = "(you)"
			}
			fmt.Fprintf(tw, "%s\tsession\t%s\t%s\t%s\t%s\n", s.Name, s.State, s.Agent, s.Task, you)
		}
		return tw.Flush()
	}
	m, err := dialMsg()
	if err != nil {
		return err
	}
	defer m.c.Close()
	ev, err := m.ask(proto.NewCommand("who", &proto.MsgWho{}))
	if err != nil {
		return err
	}
	l, ok := ev.Payload.(*proto.MsgWhoList)
	if !ok {
		return fmt.Errorf("dund answered %s: is it older than this dun? (dun dund … restart it)", ev.Type)
	}
	if len(l.Sessions) == 0 && len(l.Listeners) == 0 {
		fmt.Fprintln(w, "no live session and no listener")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, s := range l.Sessions {
		fmt.Fprintf(tw, "%s\tsession\t%s\t%s\n", s.Name, s.State, s.Task)
	}
	for _, n := range l.Listeners {
		fmt.Fprintf(tw, "%s\tlistener\t\t\n", n)
	}
	return tw.Flush()
}

func msgSend(p proto.MsgSend, w io.Writer) error {
	if p.Token == "" {
		var r struct{ To, Detail string }
		ok, err := msgCtl("msg.send", map[string]any{"to": p.To, "text": p.Text, "no_wake": p.NoWake, "timeout_s": 0}, &r)
		if ok {
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "sent to %s (%s)\n", r.To, r.Detail)
			return nil
		}
	}
	m, err := dialMsg()
	if err != nil {
		return err
	}
	defer m.c.Close()
	ev, err := m.ask(proto.NewCommand("send", &p))
	if err != nil {
		return err
	}
	if s, ok := ev.Payload.(*proto.MsgSent); ok {
		fmt.Fprintf(w, "sent to %s (%s)\n", s.To, s.Detail)
		return nil
	}
	return fmt.Errorf("dund answered %s: is it older than this dun?", ev.Type)
}

// msgRedialFor is how long a listener whose dund went away tries to listen
// again: an upgrade's or a service manager's restart takes seconds.
const msgRedialFor = 10 * time.Minute

// msgListener is one dun msg --name. When dund goes away it listens again,
// with its token and the last seq it printed: a dund restart keeps the name
// and the unread messages (internal/dund/mailbox.go), so none is lost and
// none printed twice.
type msgListener struct {
	name     string
	out, log io.Writer
	// dial is the first connection (dund started if down); redial the next
	// ones, which only wait for it: a dund stopped on purpose stays stopped.
	dial, redial func() (net.Conn, error)
	redialFor    time.Duration
	pause        time.Duration // the first wait between redials; it doubles, to 2s

	token string
	last  int64 // the last seq printed

	// quit, when closed, ends run once its current connection drops;
	// done closes when run returns. A test closes quit to end its
	// listener; the command never does (a listener runs until dund
	// is gone for redialFor).
	quit, done chan struct{}
}

func msgListen(name string, w, log io.Writer) error {
	l := &msgListener{name: name, out: w, log: log, dial: tui.DialDund, redialFor: msgRedialFor,
		pause: 100 * time.Millisecond, redial: func() (net.Conn, error) {
			return net.Dial("unix", dundcli.Socket(dunconfig.DunHome()))
		}}
	l.quit, l.done = make(chan struct{}), make(chan struct{})
	return l.run()
}

// refused is dund's no: not tried again.
type refused struct{ error }

// listen connects and claims the name, or takes it back.
func (l *msgListener) listen(dial func() (net.Conn, error)) (*msgConn, error) {
	c, err := dial()
	if err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	m := &msgConn{enc: json.NewEncoder(c), dec: json.NewDecoder(c), c: c}
	ev, err := m.ask(proto.NewCommand("listen", &proto.MsgListen{Name: l.name, Token: l.token, After: l.last, Ack: true}))
	if err != nil {
		c.Close()
		return nil, err
	}
	t, ok := ev.Payload.(*proto.MsgToken)
	if !ok {
		c.Close()
		return nil, refused{fmt.Errorf("dund answered %s: is it older than this dun?", ev.Type)}
	}
	if t.Token != l.token {
		if l.token != "" {
			fmt.Fprintln(l.log, "dun msg: dund did not keep the name; its new token follows")
			l.last = 0
		}
		l.token = t.Token
		fmt.Fprintf(l.out, "token=%s\n", t.Token)
	}
	return m, nil
}

func (l *msgListener) run() error {
	if l.done != nil {
		defer close(l.done)
	}
	m, err := l.listen(l.dial)
	if err != nil {
		return err
	}
	for {
		err := l.read(m)
		m.c.Close()
		fmt.Fprintf(l.log, "dun msg: dund went away (%v); listening again when it is back\n", err)
		if m, err = l.again(); err != nil {
			return err
		}
		fmt.Fprintln(l.log, "dun msg: listening again")
	}
}

// read prints what comes, acking each, until the connection fails.
func (l *msgListener) read(m *msgConn) error {
	for {
		var ev proto.Event
		if err := m.dec.Decode(&ev); err != nil {
			return err
		}
		in, ok := ev.Payload.(*proto.MsgIn)
		if !ok {
			continue
		}
		if in.Seq > 0 && in.Seq <= l.last {
			continue // printed before dund went away
		}
		fmt.Fprint(l.out, msgLine(in.From, in.Text))
		if in.Seq == 0 {
			continue // a dund before seqs
		}
		l.last = in.Seq
		if err := m.enc.Encode(proto.NewCommand("", &proto.MsgAck{Name: l.name, Seq: in.Seq})); err != nil {
			return err
		}
	}
}

// again listens again until dund answers, or redialFor passes.
func (l *msgListener) again() (*msgConn, error) {
	deadline := time.Now().Add(l.redialFor)
	pause := l.pause
	for {
		select {
		case <-l.quit:
			return nil, errors.New("listener stopped")
		default:
		}
		m, err := l.listen(l.redial)
		if err == nil {
			return m, nil
		}
		var no refused
		if errors.As(err, &no) || time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: listen again for a new token", err)
		}
		select {
		case <-l.quit:
			return nil, errors.New("listener stopped")
		case <-time.After(pause):
		}
		pause = min(2*pause, 2*time.Second)
	}
}

// msgLine is one message as a listener prints it: FROM>MESSAGE, or, for a
// message of several lines, FROM><h> … </h>, h a hash no line of it equals.
func msgLine(from, text string) string {
	if !strings.Contains(text, "\n") {
		return from + ">" + text + "\n"
	}
	sum := sha256.Sum256([]byte(text))
	h := hex.EncodeToString(sum[:])
	n := 8
	for n < len(h) && strings.Contains(text, "</"+h[:n]+">") {
		n++
	}
	tag := h[:n]
	return from + "><" + tag + ">\n" + strings.TrimRight(text, "\n") + "\n</" + tag + ">\n"
}
