# Test plan: st_1ma10ndsncm79e2h4k1pey

The no-own-config fallback: a global model config at $DUN_HOME/global-model.json governs a dun with no model of its own; a config with its own model never consults it; no global file changes nothing. Run with -count=5 to meet flake.

```sh produces=out.log inputs=internal/dunconfig/config.go,internal/dunconfig/config_test.go
set -euo pipefail
go test ./internal/dunconfig/... -run 'TestGlobalConfigFallback|TestConfigRoundTrip|TestLoadConfig_missingIsZero' -count=5 -v > "$OUT/out.log" 2>&1
```
