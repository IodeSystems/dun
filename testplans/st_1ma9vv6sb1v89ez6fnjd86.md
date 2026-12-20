# Test plan: st_1ma9vv6sb1v89ez6fnjd86

Locate the pinned raglit v0.11.1 module (go.mod pin) in the module cache and enumerate every ensureDaemon/findDaemon call site, every daemon flag/env var, and every drop-index mention — the raw evidence for which subcommands auto-start a daemon and whether a no-daemon switch exists.

```sh inputs=go.mod
set -eu
MC=$(go env GOMODCACHE)
R="$MC/github.com/iodesystems/raglit@v0.11.1"
echo "== pin check =="
grep -n 'iodesystems/raglit' go.mod
[ -d "$R" ] && echo "module cache present: $R" || { echo "ABSENT: $R"; exit 1; }
echo "== cmd/raglit files =="
ls -1 "$R/cmd/raglit" | head -80
echo "== ensureDaemon / findDaemon / daemonHealthy / probeDaemon call sites =="
grep -rn -E 'ensureDaemon\(|findDaemon\(|daemonHealthy\(|probeDaemon\(' "$R/cmd/raglit" || true
echo "== no-daemon / --daemon flag definitions =="
grep -rn -E 'no-daemon|BoolVar.*daemon|daemon.*Bool|RAGLIT_DAEMON|RAGLIT_HOME|RAGLIT_NO|NO_DAEMON' "$R/cmd/raglit" "$R" --include='*.go' | grep -v _test | head -100 || true
echo "== drop-index occurrences =="
grep -rn 'drop-index' "$R/cmd/raglit" | head -80 || true
```

dropindex.go delegates to addClientFlags + client(homeOf) + daemonDelete. Find those definitions to see whether the client path calls ensureDaemon and what flags/env it honours.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== addClientFlags definition =="
grep -rn -A 40 'func addClientFlags' "$R" || true
echo "== client() / daemonDelete / daemonGet helpers =="
grep -rn -E 'func (daemonDelete|daemonGet|resolveDaemon|probeDaemon|readDaemonState|startDaemonDetached|trustDaemon|warnSkew|isLoopback)' "$R" | head -60 || true
```

Read addDaemonFlag, resolveDaemon and probeDaemon verbatim: what --daemon values exist, what precedence ($RAGLIT_DAEMON, config, state file, default 127.0.0.1:7420), and what HTTP probe /api/health a no-side-effect check would need.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
grep -n -A 25 'func addDaemonFlag' "$R/daemon.go" || echo "addDaemonFlag not found"
echo "--- resolveDaemon (in main.go, not daemon.go) ---"
grep -rn -A 12 'func resolveDaemon' "$R" || echo "resolveDaemon not found"
echo "--- probeDaemon ---"
grep -n -A 30 'func probeDaemon' "$R/daemon.go" || echo "probeDaemon not found"
echo "--- readDaemonState / state file ---"
grep -rn -A 18 'func readDaemonState' "$R" --include='*.go' | head -25 || echo "readDaemonState not found"
grep -rn 'readDaemonState\|DefaultRoot()' "$R/daemon.go" | head -20 || true
```

Locate resolveDaemon, probeDaemon and the daemon state-file reader wherever they live in cmd/raglit (grep failures guarded so the block still reports).

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "--- resolveDaemon ---"; grep -rn -A 30 'func resolveDaemon' "$R" || echo "not found"
echo "--- probeDaemon ---"; grep -n -A 30 'func probeDaemon' "$R/daemon.go" || echo "not found"
echo "--- readDaemonState ---"; grep -rn -A 20 'func readDaemonState' "$R" || echo "not found"
echo "--- daemon state refs ---"; grep -rn -i 'daemon.*state\|state.*daemon' "$R"/*.go | grep -v _test | head -30 || true
echo done
```

Enumerate direct ensureDaemon callers and the shared flag helpers (addClientFlags/addTargetFlags) so candidate probes can be classified by whether they transitively auto-start.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== all ensureDaemon callers (incl. via helpers) =="
grep -rn 'ensureDaemon(' "$R" --include='*.go' | grep -v _test || true
echo "== helper definitions that may wrap ensureDaemon =="
grep -rn -E 'func (addClientFlags|addTargetFlags|addReadFlags|clientView|readView|targetView|resolveClient|daemonClient)' "$R" --include='*.go' | grep -v _test || true
echo "== grep inside those helpers for ensureDaemon (next 60 lines each) =="
for f in $(grep -rln -E 'func (addClientFlags|addTargetFlags)' "$R" --include='*.go' | grep -v _test); do echo "-- $f"; grep -n -A 60 -E 'func (addClientFlags|addTargetFlags)' "$f" | grep -E 'ensureDaemon|func |return' | head -30; done
echo done
```

Inspect the candidate probe handlers (status, doctor, health, about, index --list) for addClientFlags/addTargetFlags/ensureDaemon/defaultTarget calls in their first 30-40 lines.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
for fn in runStatus runDoctor runHealth runAbout; do echo "== $fn =="; grep -rn -A 30 "func $fn" "$R" --include='*.go' | grep -v _test | head -35 || echo "not found"; done
echo "== runIndexCmd / index --list =="
grep -rn -A 40 'func runIndexCmd' "$R" --include='*.go' | head -50 || echo "not found"
echo done
```

Check whether doctor --json (which uses resolveDaemon, not ensureDaemon) ever probes the daemon over HTTP, and what runHealth does — both are candidate safe probes.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== buildDoctorReport signature + daemon use =="
grep -n -A 25 'func buildDoctorReport' "$R/doctorreport.go" || echo "not in doctorreport.go"
grep -n 'ensureDaemon\|addClientFlags\|addTargetFlags\|defaultTarget\|probeDaemon\|daemonHealthy\|startDaemon' "$R/doctor.go" "$R/doctorreport.go" || echo "NO auto-start helpers in doctor files"
echo "== doctor --json daemon probing (http) =="
grep -n -E 'http\.(Get|NewRequest|DefaultClient)|/api/|daemon' "$R/doctorreport.go" | head -30 || true
echo "== runHealth =="
grep -rn -A 25 'func runHealth' "$R" --include='*.go' | grep -v _test | head -30 || echo "not found"
echo done
```

Check runIndexCmd and --list handling: does index --list resolve through addClientFlags/addTargetFlags (auto-start) or a local listing?

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== runIndexCmd =="; grep -rn -A 45 'func runIndexCmd' "$R" --include='*.go' | grep -v _test | head -55 || echo "not found"
echo "== indexlist / --list handling =="; grep -rn -- '--list' "$R" --include='*.go' | grep -v _test | head -25 || true
echo done
```

Find runIndexList (index --list) and check whether it goes through a daemon client (auto-start) or local disk listing.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
grep -rn -A 35 'func runIndexList' "$R" --include='*.go' | grep -v _test | head -45 || echo "not found"
echo done
```

Check about/--version (pure local?), the drop-index help text, and the daemon subcommand itself — the remaining candidates for a no-side-effect liveness check.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== runAbout =="; grep -rn -A 20 'func runAbout' "$R" --include='*.go' | grep -v _test | head -25 || echo "not found"
echo "== version handling in main =="; grep -rn 'version' "$R/main.go" | head -20 || true
echo "== drop-index helptext =="; grep -n -A 12 '"drop-index"' "$R/helptext.go" || true
echo "== daemon subcommand flags =="; grep -n -A 25 'func runDaemon' "$R/daemon.go" | head -30 || true
echo done
```

Final decisive checks: prove no --no-daemon/suppress flag exists in v0.11.1, list every --daemon flag definition, and capture the daemon state-file reader + DefaultRoot + findDaemon auto-start tail that a safe probe must replicate.

```sh
set -eu
MC=$(go env GOMODCACHE); R="$MC/github.com/iodesystems/raglit@v0.11.1/cmd/raglit"
echo "== no-daemon / suppress flags (expect NO matches) =="
grep -rn -i 'no-daemon\|no_daemon\|NO_DAEMON\|disable.*daemon\|daemon.*disable' "$R" --include='*.go' | grep -v _test || echo "NONE"
echo "== all daemon flag definitions =="
grep -rn '"daemon"' "$R" --include='*.go' | grep -v _test | head -20 || true
echo "== readDaemonState =="
grep -rn -A 18 'func readDaemonState' "$R" --include='*.go' | head -25 || echo "not found"
echo "== DefaultRoot =="
grep -rn -A 8 'func DefaultRoot' "$MC/github.com/iodesystems/raglit@v0.11.1" --include='*.go' | head -15 || true
echo "== findDaemon head =="
sed -n '186,215p' "$R/daemon.go"
echo done
```
