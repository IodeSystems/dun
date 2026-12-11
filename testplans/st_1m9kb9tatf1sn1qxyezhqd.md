# Test plan: st_1m9kb9tatf1sn1qxyezhqd

`TestDeskModelSetupComposition` walks the whole desk-driven model-setup path in one test: a dun agent on a host with no model shows `dun.setup` in `/agents` (so the desk offers "Set up a model", not a static note); `POST /setup-model` with url/key/model writes the key into dun's own config (`$DUN_HOME/config.json`, mode 0600) and nowhere under the gateway's home; the secret appears in no session log (a session log must exist for the scan to prove anything) and in no gateway log line; after setup, re-detection shows the agent configured with its model and no longer offers setup. It proves all four AMS specs.

```sh produces=composition.log
cd "$CHECKOUT"
go test ./internal/acpgw/ -run TestDeskModelSetupComposition -count=1 -v 2>&1 | tee "$OUT/composition.log"
test -s "$OUT/composition.log"
```
