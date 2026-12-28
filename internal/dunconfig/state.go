package dunconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// config.json holds settings, not state (Carl 2026-12-18; docs/decisions.md
// "config.json holds settings, not state"). config.json is what the person
// chose; what dun records about what happened lives in $DUN_HOME/state.json
// (State). A state field an older dun wrote into config.json is moved out
// on load, once (migrateState).

// State is dun's record of what happened, by $DUN_HOME: never a setting.
type State struct {
	// SpendKnown is the last real figure read off the Console (/usage
	// spend reconcile) and when: a reading, not a choice, and only true for
	// its month.
	SpendKnown SpendKnown `json:"spend_known,omitzero"`
}

// SpendKnown is a real figure and when it was true.
type SpendKnown struct {
	USD float64   `json:"usd"`
	At  time.Time `json:"at"`
}

// StateKeys are config.json's top-level keys that are state: an older dun
// wrote them there. They are moved to state.json on load, and dund's
// config watch leaves them out of the parse it compares (a move is no
// settings change).
var StateKeys = []string{"spend_known"}

// StatePath is $DUN_HOME/state.json.
func StatePath() string { return statePathOf(DunHome()) }

func statePathOf(home string) string { return filepath.Join(home, "state.json") }

// LoadState reads dun's state; no file (or a bad one) is none.
func LoadState() State { return loadStateFile(StatePath()) }

func loadStateFile(path string) State {
	var s State
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// SaveState writes dun's state, 0600, atomically.
func SaveState(s State) error { return saveStateFile(StatePath(), s) }

func saveStateFile(path string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

// UpdateState changes dun's state with f and saves it.
func UpdateState(f func(*State)) error {
	s := LoadState()
	f(&s)
	return SaveState(s)
}

// migrateState moves the state keys (StateKeys) out of the config at path:
// each is written to state.json beside it (a value state.json has already
// is kept: it is newer), then config.json is rewritten once, atomically,
// without them; the rest of the file is kept byte for byte. A config with
// none is not touched. It reports whether it moved any.
func migrateState(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return false
	}
	var found []string
	for _, k := range StateKeys {
		if _, ok := top[k]; ok {
			found = append(found, k)
		}
	}
	if len(found) == 0 {
		return false
	}
	statePath := statePathOf(homeOf(path))
	st := loadStateFile(statePath)
	var old State
	sub, _ := json.Marshal(pick(top, found))
	_ = json.Unmarshal(sub, &old)
	if st.SpendKnown.At.IsZero() {
		st.SpendKnown = old.SpendKnown
	}
	if err := saveStateFile(statePath, st); err != nil {
		log.Printf("dun: %s holds state (%v); not moved: %v", path, found, err)
		return false
	}
	out, err := dropKeys(raw, found)
	if err != nil {
		log.Printf("dun: %s holds state (%v); not moved: %v", path, found, err)
		return false
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, raw) {
		return false // written meanwhile: the next load moves it
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := fsutil.WriteAtomic(path, out, mode); err != nil {
		log.Printf("dun: %s holds state (%v); not moved: %v", path, found, err)
		return false
	}
	return true
}

func pick(m map[string]json.RawMessage, keys []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, k := range keys {
		out[k] = m[k]
	}
	return out
}

// dropKeys is the JSON object raw without its top-level keys drop, the
// rest of it byte for byte: each member is cut with the comma before it
// (the first, with the comma after it). The result must parse to raw's
// members less drop, or it is an error.
func dropKeys(raw []byte, drop []string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	type span struct{ from, to int64 }
	var cuts []span
	first := true
	for dec.More() {
		from := dec.InputOffset() // after '{' or after the last value: before the comma
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		to := dec.InputOffset()
		if slices.Contains(drop, k) {
			if n := len(cuts); n > 0 && from < cuts[n-1].to {
				from = cuts[n-1].to // the last cut took the comma already
			}
			if first {
				// the first member kept so far: cut through the comma
				// after it, so the next one's own spacing is kept
				rest := raw[to:]
				i := 0
				for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\n' || rest[i] == '\r') {
					i++
				}
				if i < len(rest) && rest[i] == ',' {
					to += int64(i + 1)
				}
			}
			cuts = append(cuts, span{from, to})
			continue
		}
		first = false
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more after the object")
	}
	var out []byte
	at := int64(0)
	for _, c := range cuts {
		out = append(out, raw[at:c.from]...)
		at = c.to
	}
	out = append(out, raw[at:]...)
	// The check: the same members, less the dropped.
	var want, got map[string]json.RawMessage
	if json.Unmarshal(raw, &want) != nil || json.Unmarshal(out, &got) != nil {
		return nil, errors.New("the cut does not parse")
	}
	for _, k := range drop {
		delete(want, k)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(wb, gb) {
		return nil, errors.New("the cut changed other members")
	}
	return out, nil
}

// RestartJSON is config.json's parse less its state keys and its live
// keys (LiveKeys, live.go), re-encoded (maps sorted): what dund's config
// watch compares, so an edit to a live key alone restarts no engine. Not
// an object: raw's own parse, re-encoded.
func RestartJSON(raw []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if m, ok := v.(map[string]any); ok {
		for _, k := range StateKeys {
			delete(m, k)
		}
		for _, k := range LiveKeys {
			delete(m, k)
		}
	}
	return json.Marshal(v)
}
