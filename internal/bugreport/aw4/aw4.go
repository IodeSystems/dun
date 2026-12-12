// Package aw4 is a bugreport.Sink that files into aw4 (docs/dun-acp.md
// "Bug reports and error logs"): POST <url>/api/v1/report with the
// project's ingest key, which is report-only and scoped to one project.
// aw4 takes the project and the source from the key, never from the body;
// it dedupes errors into sightings itself.
//
// No write token and no person's API token: whoever held one could file as
// anyone (aw4's owner, 2026-12-11). The key is read from a file and never
// sent anywhere but aw4.
package aw4

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/bugreport"
)

// Config is the sink's part of the reporter config (cmd/dun-acp
// reporter.go): no defaults in the repo; an operator's private config.
type Config struct {
	URL string `json:"url"` // aw4's base URL, e.g. https://aw4.example.org
	// IngestKeyFile holds the project's ingest key (aw4's project settings).
	IngestKeyFile string `json:"ingest_key_file"`
	Label         string `json:"label"` // what the desk calls it; default "the issue tracker"
	// IssueURL makes a link to a filed issue: {issue} is its id
	// (e.g. https://aw4.example.org/p/dun/issues/{issue}); "" gives none.
	IssueURL string `json:"issue_url"`
	// ReporterField sends the reporter as the body's "reporter" object.
	// aw4's /api/v1/report refuses fields it does not know (huma's default)
	// until it takes this one; until then the reporter rides in context's
	// "reporter.*" keys only, which it always does.
	ReporterField bool `json:"reporter_field"`
}

// Sink files into one aw4.
type Sink struct {
	cfg    Config
	key    string
	Client *http.Client
}

// New reads the ingest key and checks the config.
func New(c Config) (*Sink, error) {
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	if !strings.HasPrefix(c.URL, "https://") && !strings.HasPrefix(c.URL, "http://") {
		return nil, fmt.Errorf("aw4: url %q: an http(s) URL", c.URL)
	}
	if c.IngestKeyFile == "" {
		return nil, errors.New("aw4: ingest_key_file is required (the project's ingest key, not a write token)")
	}
	b, err := readKey(c.IngestKeyFile)
	if err != nil {
		return nil, fmt.Errorf("aw4: ingest_key_file: %w", err)
	}
	if c.Label == "" {
		c.Label = "the issue tracker"
	}
	return &Sink{cfg: c, key: b, Client: &http.Client{Timeout: 30 * time.Second}}, nil
}

var _ bugreport.Sink = (*Sink)(nil)

func (s *Sink) Name() string               { return "aw4" }
func (s *Sink) Label() string              { return s.cfg.Label }
func (s *Sink) Screenshots() bool          { return true }
func (s *Sink) Secrets() []string          { return []string{s.key} }
func (s *Sink) String() string             { return "aw4 at " + s.cfg.URL } // never the key
func (s *Sink) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }

// screenshot is aw4's ScreenshotInput.
type screenshot struct {
	Name string `json:"name,omitempty"`
	Data string `json:"data"`
}

// body is aw4's ReportInput body, and the reporter aw4 is adding.
type body struct {
	Kind        string              `json:"kind"`
	Version     string              `json:"version"`
	Summary     string              `json:"summary,omitempty"`
	Detail      string              `json:"detail,omitempty"`
	Contact     string              `json:"contact,omitempty"`
	Class       string              `json:"class,omitempty"`
	Message     string              `json:"message,omitempty"`
	Stack       string              `json:"stack,omitempty"`
	Doing       string              `json:"doing,omitempty"`
	Context     map[string]string   `json:"context,omitempty"`
	At          time.Time           `json:"at,omitempty"`
	Screenshots []screenshot        `json:"screenshots,omitempty"`
	Reporter    *bugreport.Reporter `json:"reporter,omitempty"`
}

// Kind is aw4's kind for r: a desk error uncaught is a crash, one a React
// boundary caught is handled.
func Kind(r bugreport.Report) string {
	switch r.Kind {
	case bugreport.Feature:
		return "feature"
	case bugreport.Error:
		if r.Where == "boundary" {
			return "handled"
		}
		return "crash"
	}
	return "bug"
}

// Body is what File sends for r (exported for tests).
func (s *Sink) Body(r bugreport.Report) any {
	b := body{
		Kind:    Kind(r),
		Version: strings.TrimSpace(strings.Join([]string{"desk " + r.Build, "dun-acp " + r.Version}, " · ")),
		Summary: r.Summary,
		Detail:  r.Detail,
		Contact: r.Contact,
		Message: r.Message,
		Stack:   r.Stack,
		Doing:   r.Route,
		Context: map[string]string{},
		At:      r.At.UTC(),
	}
	if r.Kind == bugreport.Error {
		b.Class = "desk " + r.Where
		if strings.TrimSpace(b.Stack) == "" {
			// aw4 needs a stack for a crash; this one says where it came from.
			b.Stack = fmt.Sprintf("at %s (%s)", r.Where, r.Route)
		}
	}
	for k, v := range r.Context {
		b.Context[k] = v
	}
	// The reporter, marked, where aw4 takes it today (context's keys).
	who := r.Reporter
	b.Context["reporter.kind"] = string(r.Kind)
	b.Context["reporter.system"] = who.System
	b.Context["reporter.device"] = who.Device
	b.Context["reporter.deviceName"] = who.DeviceName + " (unverified)"
	if who.DisplayName != "" {
		b.Context["reporter.displayName"] = who.DisplayName + " (unverified)"
	}
	b.Context["reporter.verified"] = who.Verified
	if who.User != nil {
		// The operator's user for the system (an operator-signed invite):
		// the server looked it up, so it is not the person's say-so.
		b.Context["reporter.user.id"] = who.User.ID
		b.Context["reporter.user.name"] = who.User.Name
		b.Context["reporter.user.email"] = who.User.Email
		b.Context["reporter.user.emailVerified"] = fmt.Sprint(who.User.EmailVerified)
	}
	if s.cfg.ReporterField {
		w := who
		b.Reporter = &w
	}
	for i, sc := range r.Screenshots {
		b.Screenshots = append(b.Screenshots, screenshot{Name: fmt.Sprintf("screenshot-%d", i+1), Data: base64.StdEncoding.EncodeToString(sc)})
	}
	return b
}

// File posts r to aw4's /api/v1/report.
func (s *Sink) File(ctx context.Context, r bugreport.Report) (bugreport.Ref, error) {
	j, err := json.Marshal(s.Body(r))
	if err != nil {
		return bugreport.Ref{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL+"/api/v1/report", bytes.NewReader(j))
	if err != nil {
		return bugreport.Ref{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("X-Aw4-Key", s.key) // aw4's ingest header as it is today; Authorization is where it is going
	resp, err := s.Client.Do(req)
	if err != nil {
		return bugreport.Ref{}, fmt.Errorf("aw4: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return bugreport.Ref{}, fmt.Errorf("aw4 answered %d: %s", resp.StatusCode, bugreport.Scrub(strings.TrimSpace(string(b)), s.key))
	}
	var out struct {
		Issue  string `json:"issue"`
		First  bool   `json:"first"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Issue == "" {
		return bugreport.Ref{}, errors.New("aw4: an answer with no issue")
	}
	ref := bugreport.Ref{Issue: out.Issue, First: out.First}
	// aw4's status is a word (awaiting_approval) to show; today's is the
	// reporter's follow-up path with its one-time token in it, which is a
	// credential: never passed on. The token field is never read.
	if out.Status != "" && !strings.Contains(out.Status, "/") {
		ref.Status = out.Status
	}
	if s.cfg.IssueURL != "" {
		ref.URL = strings.ReplaceAll(s.cfg.IssueURL, "{issue}", out.Issue)
	}
	return ref, nil
}
