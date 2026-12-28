package dunconfig

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A state field round-trips through state.json, never config.json.
func TestStateRoundTrip(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	if err := UpdateState(func(s *State) { s.SpendKnown = SpendKnown{USD: 40, At: at} }); err != nil {
		t.Fatal(err)
	}
	if got := LoadState().SpendKnown; got.USD != 40 || !got.At.Equal(at) {
		t.Fatalf("read back %+v", got)
	}
	if st, err := os.Stat(StatePath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("state.json: %v %v", st, err)
	}
	if err := SaveConfig(LoadConfig()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ConfigPath()); strings.Contains(string(b), "spend_known") {
		t.Fatalf("config.json holds state: %s", b)
	}
}

// An older dun's spend_known in config.json is moved to state.json on
// load, once; the rest of the file is kept byte for byte, its mode too.
func TestStateMigratesOutOfConfig(t *testing.T) {
	for _, tc := range []struct{ name, in, out string }{
		{"middle",
			"{\n  \"url\": \"http://x\",\n  \"spend_known\": {\n    \"usd\": 12.5,\n    \"at\": \"2026-12-01T10:00:00Z\"\n  },\n  \"model\": \"m\"\n}\n",
			"{\n  \"url\": \"http://x\",\n  \"model\": \"m\"\n}\n"},
		{"first",
			"{\"spend_known\": {\"usd\": 12.5, \"at\": \"2026-12-01T10:00:00Z\"},\n   \"model\":\"m\" , \"x_by_hand\": [1, 2]}",
			"{\n   \"model\":\"m\" , \"x_by_hand\": [1, 2]}"},
		{"last",
			"{\"model\": \"m\", \"spend_known\": {\"usd\": 12.5, \"at\": \"2026-12-01T10:00:00Z\"}}\n",
			"{\"model\": \"m\"}\n"},
		{"only",
			"{\"spend_known\": {\"usd\": 12.5, \"at\": \"2026-12-01T10:00:00Z\"}}",
			"{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DUN_HOME", t.TempDir())
			if err := os.WriteFile(ConfigPath(), []byte(tc.in), 0o640); err != nil {
				t.Fatal(err)
			}
			LoadConfig()
			b, _ := os.ReadFile(ConfigPath())
			if string(b) != tc.out {
				t.Fatalf("config.json\n%q\nwant\n%q", b, tc.out)
			}
			if st, _ := os.Stat(ConfigPath()); st.Mode().Perm() != 0o640 {
				t.Errorf("mode %v", st.Mode().Perm())
			}
			if got := LoadState().SpendKnown; got.USD != 12.5 || got.At.IsZero() {
				t.Fatalf("not moved to state: %+v", got)
			}
			// Once: a second load writes nothing.
			st1, _ := os.Stat(ConfigPath())
			LoadConfig()
			st2, _ := os.Stat(ConfigPath())
			if !st1.ModTime().Equal(st2.ModTime()) || st1.Size() != st2.Size() {
				t.Error("rewritten again")
			}
		})
	}
}

// A figure state.json has already is newer than the one config.json was
// left with: the move keeps it, and still takes the key out.
func TestStateMigrationKeepsStatesOwn(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if err := SaveState(State{SpendKnown: SpendKnown{USD: 99, At: at}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPath(), []byte(`{"spend_known": {"usd": 1, "at": "2026-12-01T00:00:00Z"}, "model": "m"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if LoadConfig().Model != "m" {
		t.Fatal("settings lost")
	}
	if got := LoadState().SpendKnown; got.USD != 99 {
		t.Fatalf("state's own figure replaced: %+v", got)
	}
	if b, _ := os.ReadFile(ConfigPath()); strings.Contains(string(b), "spend_known") {
		t.Fatalf("not taken out: %s", b)
	}
}

// A config with no state is never written by a load; one that does not
// parse is left as it is.
func TestStateMigrationLeavesOthers(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, in := range []string{`{"model": "m"}`, `{"model": "m",}`} {
		if err := os.WriteFile(ConfigPath(), []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		LoadConfig()
		if b, _ := os.ReadFile(ConfigPath()); string(b) != in {
			t.Errorf("%q rewritten as %q", in, b)
		}
	}
	if _, err := os.Stat(StatePath()); err == nil {
		t.Error("state.json written with no state to move")
	}
}

// RestartJSON, the watch's compare, is the same with and without the
// state keys, and with and without the live keys.
func TestRestartJSONLeavesStateOut(t *testing.T) {
	a, err := RestartJSON([]byte(`{"model": "m", "spend_known": {"usd": 1}}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := RestartJSON([]byte("{\n  \"model\": \"m\"\n}"))
	if string(a) != string(b) {
		t.Fatalf("%s != %s", a, b)
	}
	c, _ := RestartJSON([]byte(`{"model": "m", "nudges": {"agents": {"max": 5}}}`))
	if string(c) != string(b) {
		t.Fatalf("a live key counted: %s != %s", c, b)
	}
	if _, err := RestartJSON([]byte(`{`)); err == nil {
		t.Error("a bad parse was taken")
	}
}

// A save of a config running under global-model.json does not copy the
// global model into config.json (a value read, not chosen): the file
// stays the person's, and follows the global file still. A pick of the
// person's own (/model: facets.main) is saved.
func TestSaveDoesNotCopyTheGlobalModel(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if err := SaveGlobalModel(GlobalModel{URL: "https://gw.example.com/v1", Key: "sk-global", Model: "g1"}); err != nil {
		t.Fatal(err)
	}
	c := LoadConfig()
	if c.Model != "g1" {
		t.Fatalf("not adopted: %+v", c)
	}
	c.NoUpdates = true // /upgrade off
	if err := SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(ConfigPath())
	if strings.Contains(string(b), "sk-global") || strings.Contains(string(b), "g1") || !strings.Contains(string(b), "no_updates") {
		t.Fatalf("config.json: %s", b)
	}
	if err := SaveGlobalModel(GlobalModel{URL: "https://gw.example.com/v1", Key: "sk-global", Model: "g2"}); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Model != "g2" {
		t.Fatalf("stopped following global-model.json: %+v", c)
	}
	// A /login of another provider under it: the global stand-in is not saved.
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "mine", URL: "http://mine.example"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ConfigPath()); strings.Contains(string(b), "sk-global") {
		t.Fatalf("the global key was saved: %s", b)
	}
	// The person's own pick is theirs.
	if _, err := ApplyProviderOp(ProviderOp{Op: "use", Name: "mine", Model: "own"}); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Model != "own" || c.URL != "http://mine.example" {
		t.Fatalf("the pick: %+v", c)
	}
}
