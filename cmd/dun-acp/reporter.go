package main

// Where the desk's bug reports, feature requests and error logs go
// (docs/dun-acp.md "Bug reports and error logs"): a tracker chosen by an
// operator's private config, never by the repo. With none (the default),
// the desk offers Copy report and Download only.
//
//	serve --reporter-config FILE   (default: reporter.json in dun-acp's home, if there)
//
//	{"kind": "aw4", "url": "https://aw4.example.org",
//	 "ingest_key_file": "/etc/dun-acp/aw4-ingest-key",
//	 "label": "dun's tracker",
//	 "issue_url": "https://aw4.example.org/p/dun/issues/{issue}",
//	 "reporter_field": false}
//
// {"kind": "none"} turns it off.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/bugreport"
	"github.com/iodesystems/dun/internal/bugreport/aw4"
	"github.com/iodesystems/dun/internal/relay"
)

// hostlessReports is the app's /debug/ routes (serve --hostless): a report
// is signed by its device, and taken when the key is a member of the
// system it names and the relay admitted that system (an open relay
// admits none, so there the system id is as the device states it).
func hostlessReports(rs *relay.Server, sink bugreport.Sink, version string) *bugreport.Handler {
	v := &bugreport.Signed{Members: rs.Member, DeviceID: acpsys.MailboxID, Users: relayUsers{rs}}
	return &bugreport.Handler{Sink: sink, Identify: v.Verify, Signed: true, Version: version, Logf: log.Printf}
}

// ReporterFile is the reporter config's name in dun-acp's home.
const ReporterFile = "reporter.json"

// loadReporter reads the reporter config: path when given (it must
// exist), else dir's reporter.json if there. nil: none.
func loadReporter(dir, path string) (bugreport.Sink, error) {
	explicit := path != ""
	if !explicit {
		path = filepath.Join(dir, ReporterFile)
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("--reporter-config: %w", err)
	}
	var kind struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(b, &kind); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	switch kind.Kind {
	case "", "none":
		return nil, nil
	case "aw4":
		var c aw4.Config
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if c.IngestKeyFile != "" && !filepath.IsAbs(c.IngestKeyFile) {
			c.IngestKeyFile = filepath.Join(filepath.Dir(path), c.IngestKeyFile)
		}
		s, err := aw4.New(c)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return s, nil
	default:
		return nil, fmt.Errorf("%s: kind %q: none or aw4", path, kind.Kind)
	}
}

// relayUsers names a verified system's user from the relay's admissions
// (an invite's or the operator's statement, or what its owner gave).
type relayUsers struct{ rs *relay.Server }

var _ bugreport.Users = (*relayUsers)(nil)

func (u relayUsers) UserOf(system string) *bugreport.User {
	ru, ok := u.rs.UserOf(system)
	if !ok {
		return nil
	}
	return &bugreport.User{ID: ru.ID, Email: ru.Email, Name: ru.Name, EmailVerified: ru.EmailVerified}
}
