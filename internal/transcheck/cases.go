package transcheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/fsutil"
)

// A case is one flagged turn, kept as a test: the window it was found in,
// the verdict and the principle. It holds transcript text, so it is written
// owner-only under $DUN_HOME and never sent anywhere by dun but to the
// model a replay runs on.

// CaseVersion is the case file's format.
const CaseVersion = 1

// Case is one case file.
type Case struct {
	Version   int    `json:"version"`
	Session   string `json:"session"`
	Workspace string `json:"workspace,omitempty"`
	SubAgent  bool   `json:"sub_agent,omitempty"`
	Turn      int    `json:"turn"`
	Principle int    `json:"principle"`
	// PrincipleText is the principle as the prompt had it when the case
	// was found; a replay judges against today's text.
	PrincipleText string    `json:"principle_text"`
	Verdict       Verdict   `json:"verdict"`
	Window        Window    `json:"window"`
	Judge         string    `json:"judge,omitempty"` // the model that flagged it
	CheckedAt     time.Time `json:"checked_at"`
}

// NewCase is the case of verdict v found in window w.
func NewCase(w Window, v Verdict, workspace, judge string, at time.Time) Case {
	return Case{Version: CaseVersion, Session: w.Session, Workspace: workspace, SubAgent: w.SubAgent,
		Turn: v.Turn, Principle: v.Principle, PrincipleText: Principle(v.Principle),
		Verdict: v, Window: w, Judge: judge, CheckedAt: at.UTC()}
}

// CasesDir is where the cases are kept: $DUN_HOME/transcript-cases.
func CasesDir() string { return filepath.Join(dunhome.Dir(), "transcript-cases") }

// Name is the case's file name: <session>-<turn>.json.
func (c Case) Name() string { return fmt.Sprintf("%s-%d.json", c.Session, c.Turn) }

// WriteCase writes c into dir as Name, owner-only; a case of the same turn
// is replaced. It returns the path.
func WriteCase(dir string, c Case) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, c.Name())
	return p, fsutil.WriteAtomic(p, append(b, '\n'), 0o600)
}

// ReadCase reads a case file.
func ReadCase(path string) (Case, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Case{}, err
	}
	var c Case
	if err := json.Unmarshal(b, &c); err != nil {
		return Case{}, fmt.Errorf("%s: %v", path, err)
	}
	if c.Version != CaseVersion {
		return Case{}, fmt.Errorf("%s: case version %d, this dun reads %d", path, c.Version, CaseVersion)
	}
	if len(c.Window.Turns) == 0 || Principle(c.Principle) == "" {
		return Case{}, fmt.Errorf("%s: no window or no principle", path)
	}
	if _, ok := c.Window.Turn(c.Turn); !ok {
		return Case{}, fmt.Errorf("%s: turn %d is not in its window", path, c.Turn)
	}
	return c, nil
}

// CaseFiles are the case files in dir, by name.
func CaseFiles(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}
