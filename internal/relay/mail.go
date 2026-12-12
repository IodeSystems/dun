package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Mail for verifying a self-registered user's email (docs/relay.md
// "Users"). The relay sends one kind of message, a confirmation code, and
// only through a Mailer: SendGrid in production, or the log in
// development (refused without its dev flag).

// Mail is one message.
type Mail struct {
	To, Subject, Text string
}

// Mailer sends mail.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// SendGrid sends through SendGrid's v3 Mail Send API. The token is an API
// key with the Mail Send permission only; it is read from a private file,
// sent only to SendGrid, and never logged.
type SendGrid struct {
	Token    string
	From     string // a verified sender (single sender or an authenticated domain)
	FromName string
	// Endpoint is the API's URL (tests); "" is SendGrid's.
	Endpoint string
	Client   *http.Client
	// Tries bounds the attempts on a 429 or 5xx (default 4); Wait waits
	// between them (tests replace it; default a timer, honouring ctx).
	Tries int
	Wait  func(ctx context.Context, d time.Duration) error
}

// SendGridEndpoint is the v3 Mail Send API.
const SendGridEndpoint = "https://api.sendgrid.com/v3/mail/send"

func waitCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Send posts m; 202 is sent. A 429 or 5xx is tried again, backing off
// (1 s, 2 s, 4 s, or the 429's Retry-After up to 30 s); any other status
// is an error at once.
func (g *SendGrid) Send(ctx context.Context, m Mail) error {
	from := map[string]string{"email": g.From}
	if g.FromName != "" {
		from["name"] = g.FromName
	}
	body, err := json.Marshal(map[string]any{
		"personalizations": []any{map[string]any{"to": []any{map[string]string{"email": m.To}}}},
		"from":             from,
		"subject":          m.Subject,
		"content":          []any{map[string]string{"type": "text/plain", "value": m.Text}},
	})
	if err != nil {
		return err
	}
	ep, cl, tries, wait := g.Endpoint, g.Client, g.Tries, g.Wait
	if ep == "" {
		ep = SendGridEndpoint
	}
	if cl == nil {
		cl = &http.Client{Timeout: 20 * time.Second}
	}
	if tries <= 0 {
		tries = 4
	}
	if wait == nil {
		wait = waitCtx
	}
	backoff := time.Second
	for i := 0; ; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+g.Token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			// The error names the URL, never the token (it is in a header).
			return fmt.Errorf("sendgrid: %w", err)
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusOK {
			return nil
		}
		err = fmt.Errorf("sendgrid: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 || i+1 >= tries {
			return err
		}
		d := backoff
		if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
			d = min(time.Duration(s)*time.Second, 30*time.Second)
		}
		if err := wait(ctx, d); err != nil {
			return err
		}
		backoff *= 2
	}
}

// LogMailer writes the message's text to the log, never its address: for
// development only (Server.SetMailer refuses it without dev).
type LogMailer struct {
	Logf func(string, ...any)
}

func (l LogMailer) Send(_ context.Context, m Mail) error {
	l.Logf("relay: dev log mailer (not sent): %s: %s", m.Subject, strings.ReplaceAll(m.Text, "\n", " "))
	return nil
}

// MailConfigFile is the mail settings' file in the relay's state directory.
const MailConfigFile = "mail.json"

// MailConfig is the relay's mail settings (MailConfigFile, private):
//
//	{"provider": "sendgrid", "token_file": "/path/sendgrid.token",
//	 "from": "noreply@example.com", "from_name": "dun"}
//
// or {"provider": "log"} in development. token_file, if relative, is
// beside the config.
type MailConfig struct {
	Provider  string `json:"provider"`
	TokenFile string `json:"token_file,omitempty"`
	From      string `json:"from,omitempty"`
	FromName  string `json:"from_name,omitempty"`
}

// LoadMailer reads a mail config; (nil, nil) when file does not exist.
func LoadMailer(file string, logf func(string, ...any)) (Mailer, error) {
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c MailConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	switch c.Provider {
	case "sendgrid":
		if c.TokenFile == "" || c.From == "" {
			return nil, fmt.Errorf("%s: sendgrid needs token_file and from", file)
		}
		tf := c.TokenFile
		if !filepath.IsAbs(tf) {
			tf = filepath.Join(filepath.Dir(file), tf)
		}
		tok, err := os.ReadFile(tf)
		if err != nil {
			return nil, fmt.Errorf("%s: token_file: %w", file, err)
		}
		t := strings.TrimSpace(string(tok))
		if t == "" {
			return nil, fmt.Errorf("%s: token_file %s is empty", file, tf)
		}
		if _, err := checkEmail(c.From); err != nil {
			return nil, fmt.Errorf("%s: from: %w", file, err)
		}
		return &SendGrid{Token: t, From: c.From, FromName: c.FromName}, nil
	case "log":
		return LogMailer{Logf: logf}, nil
	}
	return nil, fmt.Errorf("%s: provider %q: sendgrid or log", file, c.Provider)
}

// errDevMailer: the log mailer without the dev flag.
var errDevMailer = errors.New("the log mailer writes confirmation codes to the log: it is for development only (serve --dev-mail-log allows it)")
