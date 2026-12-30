package dundcli

import (
	"os"
	"testing"
)

// Off argv, the key must reach the engine some other way: the dund the starter
// starts carries it as DUN_LLM_KEY, which the engine dund spawns inherits.
// Without this, a --key user with no DUN_LLM_KEY in the environment would
// have a key that is off argv and never reaches the engine.
func TestKeyOnTheDundEnv(t *testing.T) {
	t.Setenv("DUN_LLM_KEY", "")
	env := dundServeEnv("sk-secret")
	if v := envValue("DUN_LLM_KEY", env); v != "sk-secret" {
		t.Fatalf("dund env DUN_LLM_KEY = %q, want the passed key", v)
	}

	// No DUN_LLM_KEY in the environment at all: the passed key must be added,
	// not lost in the copy of the process environment.
	os.Unsetenv("DUN_LLM_KEY")
	t.Cleanup(func() { t.Setenv("DUN_LLM_KEY", "") })
	env = dundServeEnv("sk-secret")
	if v := envValue("DUN_LLM_KEY", env); v != "sk-secret" {
		t.Fatalf("dund env DUN_LLM_KEY = %q with the env var absent, want the passed key", v)
	}

	// A key already in the environment is not overridden by the one on the CLI.
	t.Setenv("DUN_LLM_KEY", "env-key")
	env = dundServeEnv("cli-key")
	if v := envValue("DUN_LLM_KEY", env); v != "env-key" {
		t.Fatalf("dund env DUN_LLM_KEY = %q, want the environment's", v)
	}
	// A cleared (empty) environment value is not a key: the passed one fills it.
	t.Setenv("DUN_LLM_KEY", "")
	env = dundServeEnv("cli-key")
	if v := envValue("DUN_LLM_KEY", env); v != "cli-key" {
		t.Fatalf("dund env DUN_LLM_KEY = %q, want the passed key (empty env value is absent)", v)
	}
}

// A dund the client starts carries none of the client's run: its session
// markers and `dun -p`'s routing stay the client's (runEnv).
func TestDundServeEnvDropsTheRun(t *testing.T) {
	for _, k := range runEnv {
		t.Setenv(k, "x")
	}
	t.Setenv("DUN_HOME", "/h")
	env := dundServeEnv("")
	for _, k := range runEnv {
		if v := envValue(k, env); v != "" {
			t.Errorf("%s=%q reached dund", k, v)
		}
	}
	if envValue("DUN_HOME", env) != "/h" || envValue("DUN_CHILD", env) != "1" {
		t.Fatalf("env: %v", env)
	}
}
