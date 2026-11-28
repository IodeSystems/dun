package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/fsutil"
)

// capstore.go — dun's copy of what agentkit learns about each (endpoint,
// model, provider): the capability record (agentkit llm/capabilities.go;
// provider since v0.43.0: the gateway route that served the facts). agentkit
// keeps only the Client's in-memory record and reports each change through
// OnLearn; dun keeps the records in $DUN_HOME/capabilities, one file per
// (endpoint, model) holding every provider's record (capsRecordFile), and
// seeds every Client it makes from it, so a refusal is paid for once, not once
// per session (USER 2026-11-07: agentkit learns, the host stores).
//
// The provider's effort_off (dunconfig.ProviderConfig.EffortOff) is pinned as
// a host fact: learning never replaces it.

// CapsDir is where the records are kept.
func CapsDir() string { return filepath.Join(DunHome(), "capabilities") }

// capsFile is the record's file for (endpoint, model). Hashed: an endpoint is
// a URL and a model id may hold slashes; the file itself names both.
func capsFile(endpoint, model string) string { return capsFileIn(CapsDir(), endpoint, model) }

func capsFileIn(dir, endpoint, model string) string {
	sum := sha256.Sum256([]byte(endpoint + "\n" + model))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
}

// capsMu serializes writes: OnLearn runs on request goroutines, and a parent
// and its children may share an (endpoint, model).
var capsMu sync.Mutex

// capsStores counts the background stores OnLearn starts.
var capsStores sync.WaitGroup

// WaitCapsStores returns when every background store TrackCaps started has
// finished. A test calls it before its store directory is removed.
func WaitCapsStores() { capsStores.Wait() }

// capsRecordFile is one file of the store: every provider record of one
// (endpoint, model). The "" record (a direct endpoint, or what is true of the
// endpoint as a whole) is the top-level Facts, as files before agentkit
// v0.43.0 wrote it, so an older file loads as the "" record and an older dun
// reading a newer file sees the "" record and ignores Providers. Providers
// holds the record of each gateway route (llm.Capabilities.Provider:
// corrallm's served model, OpenRouter's upstream, or both joined "/").
type capsRecordFile struct {
	Endpoint  string
	Model     string
	Facts     map[string]llm.Fact
	Providers map[string]map[string]llm.Fact `json:",omitempty"`
}

// LoadCaps is the stored "" record for (endpoint, model); empty when none.
func LoadCaps(endpoint, model string) llm.Capabilities {
	return LoadCapsIn(CapsDir(), endpoint, model)
}

// LoadCapsIn is LoadCaps from the store in dir: for dund, whose home is its
// --home, not $DUN_HOME.
func LoadCapsIn(dir, endpoint, model string) llm.Capabilities {
	capsMu.Lock()
	defer capsMu.Unlock()
	return loadCapsLocked(dir, endpoint, model)[0]
}

// LoadProviderCapsIn is every stored record for (endpoint, model), "" first
// then by provider: what a Client is seeded with, one SetCapabilities call
// each.
func LoadProviderCapsIn(dir, endpoint, model string) []llm.Capabilities {
	capsMu.Lock()
	defer capsMu.Unlock()
	return loadCapsLocked(dir, endpoint, model)
}

// loadCapsLocked is the stored records, "" first (always present, empty when
// none) then the providers sorted.
func loadCapsLocked(dir, endpoint, model string) []llm.Capabilities {
	recs := []llm.Capabilities{{Endpoint: endpoint, Model: model, Facts: map[string]llm.Fact{}}}
	f, ok := readCapsFile(dir, endpoint, model)
	if !ok {
		return recs
	}
	if f.Facts != nil {
		recs[0].Facts = f.Facts
	}
	provs := make([]string, 0, len(f.Providers))
	for p := range f.Providers {
		if p != "" {
			provs = append(provs, p)
		}
	}
	sort.Strings(provs)
	for _, p := range provs {
		facts := f.Providers[p]
		if facts == nil {
			facts = map[string]llm.Fact{}
		}
		recs = append(recs, llm.Capabilities{Endpoint: endpoint, Model: model, Provider: p, Facts: facts})
	}
	return recs
}

func readCapsFile(dir, endpoint, model string) (capsRecordFile, bool) {
	b, err := os.ReadFile(capsFileIn(dir, endpoint, model))
	if err != nil {
		return capsRecordFile{}, false
	}
	var f capsRecordFile
	if json.Unmarshal(b, &f) != nil || f.Endpoint != endpoint || f.Model != model {
		return capsRecordFile{}, false // a hash collision or a damaged file: start over
	}
	return f, true
}

// storeSnapshot writes every provider record of c, as they are now, to the
// store. Taken under capsMu, so whichever write runs last writes the latest
// state: two changes to one key in quick succession cannot leave the older
// value on disk. Host facts are not stored: they come from the config on every
// start, and a stored one would outlive its config line. The records come from
// ProviderCapabilities, never Capabilities: that is the merged view, and
// stored as "" it would pin every route's refusals onto the endpoint.
func storeSnapshot(c *llm.Client) error {
	capsMu.Lock()
	defer capsMu.Unlock()
	return storeLocked(CapsDir(), c.ProviderCapabilities(), true)
}

// StoreCapsIn writes the record snap to the store in dir, replacing the one
// kept for its (endpoint, model, provider) and keeping the other providers'.
// Host facts are not stored (storeSnapshot). For a record a probe built
// outside a Client's traffic: dund's model roles (internal/ragd/probe.go).
func StoreCapsIn(dir string, snap llm.Capabilities) error {
	capsMu.Lock()
	defer capsMu.Unlock()
	return storeLocked(dir, []llm.Capabilities{snap}, false)
}

// StoreProviderCapsIn writes recs (one Client's ProviderCapabilities) to the
// store in dir, replacing every record kept for their (endpoint, model).
func StoreProviderCapsIn(dir string, recs []llm.Capabilities) error {
	capsMu.Lock()
	defer capsMu.Unlock()
	return storeLocked(dir, recs, true)
}

// storeLocked writes recs, all of one (endpoint, model), into its file.
// replace drops the providers recs does not name; otherwise they are kept.
func storeLocked(dir string, recs []llm.Capabilities, replace bool) error {
	if len(recs) == 0 {
		return nil
	}
	endpoint, model := recs[0].Endpoint, recs[0].Model
	f := capsRecordFile{Endpoint: endpoint, Model: model}
	if !replace {
		if old, ok := readCapsFile(dir, endpoint, model); ok {
			f = old
		}
	}
	for _, r := range recs {
		if r.Endpoint != endpoint || r.Model != model {
			return fmt.Errorf("capabilities: records of %s %s and %s %s in one store call", endpoint, model, r.Endpoint, r.Model)
		}
		facts := maps.Clone(r.Facts)
		if facts == nil {
			facts = map[string]llm.Fact{}
		}
		for k, fact := range facts {
			if fact.Source == llm.SourceHost {
				delete(facts, k)
			}
		}
		if r.Provider == "" {
			f.Facts = facts
			continue
		}
		if f.Providers == nil {
			f.Providers = map[string]map[string]llm.Fact{}
		}
		f.Providers[r.Provider] = facts
	}
	if f.Facts == nil {
		f.Facts = map[string]llm.Fact{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 0600 as before: the old CreateTemp opened 0600 and never chmod'd, so the
	// record was never world-readable. WriteAtomic creates the dir 0700 where
	// it does not already exist (0755 before), a narrowing no reader depends
	// on.
	return fsutil.WriteAtomic(capsFileIn(dir, endpoint, model), b, 0o600)
}

// TrackCaps seeds c from the store, pins off as the provider's effort_off
// (when set), and stores what c learns from here on. Call it once per Client,
// before its first request: the main client and every child client.
func TrackCaps(c *llm.Client, effortOff string) {
	snap := c.Capabilities()
	stored := LoadProviderCapsIn(CapsDir(), snap.Endpoint, snap.Model)
	if effortOff != "" { // a host fact of the endpoint: the "" record, stored[0]
		stored[0].Facts[llm.CapReasoningOff] = llm.Fact{Value: effortOff, Source: llm.SourceHost,
			Evidence: "provider config effort_off (or DUN_EFFORT_OFF)", At: time.Now()}
	}
	for _, rec := range stored {
		c.SetCapabilities(rec)
	}
	c.OnLearn = func(l llm.Learned) {
		// OnLearn must not block the request, nor re-enter the Client:
		// the snapshot is taken in the background, under the store's lock.
		capsStores.Add(1)
		go func() {
			defer capsStores.Done()
			if err := storeSnapshot(c); err != nil {
				log.Printf("dun: capabilities: not stored: %v", err)
			}
		}()
		where := l.Model
		if l.Provider != "" {
			where += " via " + l.Provider
		}
		log.Printf("dun: capabilities: %s %s: %s = %q (%s: %s)", l.Endpoint, where, l.Key, l.Fact.Value, l.Fact.Source, l.Fact.Evidence)
		capsChanged()
	}
	// A translation changes what goes on the wire; it is never silent. An
	// effort one changes the role table's effective level.
	c.OnTranslate = func(t llm.Translation) {
		noteCapClamp(snap.Endpoint, snap.Model, t) // the rounds ledger (repairs.go)
		if t.Reason != "" {
			log.Printf("dun: capabilities: sent %s=%q (asked %q): %s", t.Key, t.Sent, t.Wanted, t.Reason)
		} else {
			log.Printf("dun: capabilities: sent %s=%q (asked %q)", t.Key, t.Sent, t.Wanted)
		}
		if t.Key == "effort" {
			capsChanged()
		}
	}
}

// onCapsChanged is what runs when a client learns a fact or changes the
// effort it sends (OnCapsChanged).
var onCapsChanged atomic.Pointer[func()]

// OnCapsChanged sets what runs, in the background, each time a client
// TrackCaps tracks learns a fact or sends another effort than asked: the
// engine re-sends the settings event, whose role table shows the effective
// levels. nil stops it.
func OnCapsChanged(f func()) {
	if f == nil {
		onCapsChanged.Store(nil)
		return
	}
	onCapsChanged.Store(&f)
}

// capsChanged runs the OnCapsChanged func off the request's goroutine: it
// must not block the request nor re-enter the Client.
func capsChanged() {
	if f := onCapsChanged.Load(); f != nil {
		go (*f)()
	}
}

// CapsReport is the record as /model shows it: one line per fact, with where
// it came from and when.
func CapsReport(c llm.Capabilities) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s", c.Model, c.Endpoint)
	if len(c.Facts) == 0 {
		b.WriteString("\nnothing known yet: dun learns from traffic and refusals; /model probe checks now (a few short requests)")
		return b.String()
	}
	keys := make([]string, 0, len(c.Facts))
	for k := range c.Facts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := c.Facts[k]
		fmt.Fprintf(&b, "\n%-28s %-14s %s, %s", k, f.Value, f.Source, f.At.Local().Format("2006-01-02 15:04"))
		if f.Evidence != "" {
			fmt.Fprintf(&b, " · %s", f.Evidence)
		}
	}
	return b.String()
}
