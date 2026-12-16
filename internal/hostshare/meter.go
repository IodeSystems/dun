package hostshare

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Use is one caller's use of one offer over a day, counted on the owner.
type Use struct {
	// USD is the spend the provider reported (its usage.cost, or LiteLLM's
	// cost header). A provider that reports none counts calls and tokens
	// only, and its cap is never reached.
	USD        float64 `json:"usd"`
	Calls      int     `json:"calls"`
	Prompt     int64   `json:"promptTokens,omitempty"`
	Completion int64   `json:"completionTokens,omitempty"`
	Refused    int     `json:"refused,omitempty"`
}

func (u *Use) add(v Use) {
	u.USD += v.USD
	u.Calls += v.Calls
	u.Prompt += v.Prompt
	u.Completion += v.Completion
	u.Refused += v.Refused
}

// meterKeep is how many days share-usage.json keeps.
const meterKeep = 8

// meter is share-usage.json: by day (the owner's local date), caller and
// subject.
type meter struct {
	path string

	mu   sync.Mutex
	days map[string]map[string]map[string]*Use // day → caller → subject
}

func dayOf(t time.Time) string { return t.Format("2006-01-02") }

func openMeter(path string) *meter {
	m := &meter{path: path, days: map[string]map[string]map[string]*Use{}}
	if b, err := os.ReadFile(path); err == nil { // unreadable or missing: counting starts again
		_ = json.Unmarshal(b, &m.days)
		if m.days == nil {
			m.days = map[string]map[string]map[string]*Use{}
		}
	}
	return m
}

// get is caller's use of subject on day.
func (m *meter) get(day, caller, subject string) Use {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u := m.days[day][caller][subject]; u != nil {
		return *u
	}
	return Use{}
}

// bySubject is every caller's use of subject on day.
func (m *meter) bySubject(day, subject string) map[string]Use {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]Use{}
	for caller, subs := range m.days[day] {
		if u := subs[subject]; u != nil {
			out[caller] = *u
		}
	}
	return out
}

// add counts v and writes the file.
func (m *meter) add(day, caller, subject string, v Use) {
	m.mu.Lock()
	d := m.days[day]
	if d == nil {
		d = map[string]map[string]*Use{}
		m.days[day] = d
	}
	c := d[caller]
	if c == nil {
		c = map[string]*Use{}
		d[caller] = c
	}
	u := c[subject]
	if u == nil {
		u = &Use{}
		c[subject] = u
	}
	u.add(v)
	if len(m.days) > meterKeep {
		ds := make([]string, 0, len(m.days))
		for k := range m.days {
			ds = append(ds, k)
		}
		sort.Strings(ds)
		for _, k := range ds[:len(ds)-meterKeep] {
			delete(m.days, k)
		}
	}
	defer m.mu.Unlock()
	if b, err := json.Marshal(m.days); err == nil && m.path != "" {
		_ = fsutil.WriteAtomic(m.path, b, 0o600) // under mu: two adds never write out of order
	}
}
