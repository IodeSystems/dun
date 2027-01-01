# Test plan: st_1mb8z5khr61m5q25pnz2ap

Probe: does this box have docker, go, node, and a prebuilt cache for bin/ux-desk render-build / trial?

```sh produces=probe.log inputs=bin/ux-desk,docs/notes/budgets.md
set -e
{
echo "pwd=$(pwd) HEAD=$(git rev-parse HEAD)"
docker --version
docker info --format '{{.ServerVersion}}'
go version
node --version
ls -ld /mnt/ssd/games/.cache/dun-ux || echo "no dun-ux cache"
df -h . | head -5
free -g | head -3
nproc
echo "OUT=$OUT"
} > "$OUT/probe.log" 2>&1
cat "$OUT/probe.log"
```

Probe again, recording each tool's presence separately so a missing tool is named, not fatal to the record.

```sh produces=probe2.log inputs=bin/ux-desk,docs/notes/budgets.md
set -e
{
echo "pwd=$(pwd) HEAD=$(git rev-parse HEAD)"
echo "docker: $(docker --version 2>&1 || echo MISSING) rc=$?"
echo "docker-info: $(docker info --format '{{.ServerVersion}}' 2>&1 || echo MISSING) rc=$?"
echo "go: $(go version 2>&1 || echo MISSING) rc=$?"
echo "node: $(node --version 2>&1 || echo MISSING) rc=$?"
echo "cache: $(ls -ld /mnt/ssd/games/.cache/dun-ux 2>&1 || echo absent)"
df -h . | head -5
free -g | head -3
nproc
echo "OUT=$OUT"
} > "$OUT/probe2.log" 2>&1
cat "$OUT/probe2.log"
command -v docker
```

Can this box start a Docker daemon (dockerd present, sudo available)? The trial needs it; docker info failed with no socket.

```sh produces=probe3.log inputs=bin/ux-desk
set -e
{
echo "id: $(id)"
echo "dockerd: $(command -v dockerd || echo absent)"
echo "podman: $(command -v podman || echo absent)"
echo "sudo: $(sudo -n true 2>&1 || echo no-nopasswd-sudo) rc=$?"
echo "docker-sock: $(ls -l /var/run/docker.sock /run/docker.sock 2>&1 || echo absent)"
echo "XDG: $XDG_RUNTIME_DIR DOCKER_HOST=$DOCKER_HOST"
ls -ld /run/user/* 2>&1 | head -5
ps aux 2>/dev/null | grep -i dockerd | grep -v grep || echo "no dockerd process"
} > "$OUT/probe3.log" 2>&1
cat "$OUT/probe3.log"
test -n "$(command -v dockerd)"
```

Attempt a rootless dockerd (vfs, no iptables/bridge) on a socket under $OUT, for this block only.

```sh produces=dockerd.log,dockerd.pid inputs=bin/ux-desk
set -e
mkdir -p "$OUT/docker-home"
export HOME="$OUT/docker-home" XDG_RUNTIME_DIR="$OUT/docker-home/run" DOCKER_CONFIG="$OUT/docker-home/.docker"
mkdir -p "$XDG_RUNTIME_DIR"
echo "subuid: $(grep '^nthalk' /etc/subuid 2>&1 || echo none) subgid: $(grep '^nthalk' /etc/subgid 2>&1 || echo none)"
echo "newuidmap: $(command -v newuidmap || echo absent) fuse-overlayfs: $(command -v fuse-overlayfs || echo absent) slirp4netns: $(command -v slirp4netns || echo absent)"
nohup dockerd --host="unix://$XDG_RUNTIME_DIR/docker.sock" --data-root="$OUT/docker-home/data" --exec-root="$OUT/docker-home/exec" --storage-driver=vfs --iptables=false --bridge=none --ip-masq=false >"$OUT/dockerd.log" 2>&1 &
echo "dockerd pid $!" > "$OUT/dockerd.pid"
for i in $(seq 1 30); do
  if DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info >/dev/null 2>&1; then echo "docker up after ${i}s"; break; fi
  sleep 1
  if [ "$i" = 30 ]; then echo "docker did not come up"; tail -40 "$OUT/dockerd.log"; exit 1; fi
done
DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info --format '{{.ServerVersion}} {{.Driver}}'
tail -20 "$OUT/dockerd.log"
```

Retry rootless dockerd with DOCKER_ROOTLESS=1.

```sh produces=dockerd2.log,dockerd2.pid inputs=bin/ux-desk
set -e
mkdir -p "$OUT/docker-home2"
export HOME="$OUT/docker-home2" XDG_RUNTIME_DIR="$OUT/docker-home2/run" DOCKER_CONFIG="$OUT/docker-home2/.docker" DOCKER_ROOTLESS=1
mkdir -p "$XDG_RUNTIME_DIR"
nohup dockerd --host="unix://$XDG_RUNTIME_DIR/docker.sock" --data-root="$OUT/docker-home2/data" --exec-root="$OUT/docker-home2/exec" --storage-driver=vfs --iptables=false --bridge=none --ip-masq=false >"$OUT/dockerd2.log" 2>&1 &
echo "dockerd pid $!" > "$OUT/dockerd2.pid"
for i in $(seq 1 60); do
  if DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info >/dev/null 2>&1; then echo "docker up after ${i}s"; break; fi
  sleep 1
  if [ "$i" = 60 ]; then echo "docker did not come up"; tail -60 "$OUT/dockerd2.log"; exit 1; fi
done
DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info --format '{{.ServerVersion}} {{.Driver}}'
tail -20 "$OUT/dockerd2.log"
```

Check for dockerd-rootless.sh / rootlesskit and userns capability, which plain dockerd as uid 1000 did not trigger.

```sh produces=probe4.log inputs=bin/ux-desk
set -e
{
echo "dockerd-rootless: $(command -v dockerd-rootless.sh || echo absent)"
echo "rootlesskit: $(command -v rootlesskit || echo absent)"
ls -l /usr/bin/*rootless* /usr/bin/dockerd* 2>&1 || true
echo "uid=$(id -u) caps: $(grep Cap /proc/self/status)"
echo "no_new_privs: $(grep NoNewPrivs /proc/self/status)"
cat /proc/sys/kernel/unprivileged_userns_clone 2>&1 || echo "no userns_clone knob"
cat /proc/sys/user/max_user_namespaces 2>&1 || true
} > "$OUT/probe4.log" 2>&1
cat "$OUT/probe4.log"
test -n "$(command -v dockerd-rootless.sh || true)"
```

Run dockerd under rootlesskit (slirp4netns) — the standard rootless entry when dockerd-rootless.sh is absent.

```sh produces=dockerd3.log,dockerd3.pid inputs=bin/ux-desk
set -e
mkdir -p "$OUT/docker-home3/run"
export HOME="$OUT/docker-home3" XDG_RUNTIME_DIR="$OUT/docker-home3/run" DOCKER_CONFIG="$OUT/docker-home3/.docker" DOCKER_ROOTLESS=1
nohup rootlesskit --net=slirp4netns --disable-host-loopback dockerd --host="unix://$XDG_RUNTIME_DIR/docker.sock" --data-root="$OUT/docker-home3/data" --exec-root="$OUT/docker-home3/exec" --storage-driver=vfs --iptables=false --bridge=none --ip-masq=false >"$OUT/dockerd3.log" 2>&1 &
echo "rootlesskit pid $!" > "$OUT/dockerd3.pid"
for i in $(seq 1 90); do
  if DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info >/dev/null 2>&1; then echo "docker up after ${i}s"; break; fi
  sleep 1
  if [ "$i" = 90 ]; then echo "docker did not come up"; tail -80 "$OUT/dockerd3.log"; exit 1; fi
done
DOCKER_HOST="unix://$XDG_RUNTIME_DIR/docker.sock" docker info --format '{{.ServerVersion}} {{.Driver}}'
tail -30 "$OUT/dockerd3.log"
```

Test whether user+mount namespaces can be created at all in this sandbox (rootlesskit failed with operation not permitted).

```sh produces=probe5.log inputs=bin/ux-desk
set -e
{
echo "unshare -U true: $(unshare -U true 2>&1; echo rc=$?)"
echo "unshare -Ur true: $(unshare -Ur true 2>&1; echo rc=$?)"
echo "unshare -Urn true: $(unshare -Urn true 2>&1; echo rc=$?)"
rootlesskit --help 2>&1 | head -40
} > "$OUT/probe5.log" 2>&1
cat "$OUT/probe5.log"
unshare -Ur true
```

Look for any other docker socket/daemon or host chromium that could substitute for the sealed container.

```sh produces=probe6.log inputs=bin/ux-desk
set -e
{
echo "newuidmap: $(ls -l /usr/bin/newuidmap 2>&1)"
echo "sockets: $(find /run /var/run /tmp -maxdepth 3 -name '*docker*' -o -maxdepth 3 -name '*.sock' 2>/dev/null | head -20)"
echo "chromium: $(command -v chromium chromium-browser google-chrome google-chrome-stable 2>&1 || echo absent)"
echo "systemctl: $(systemctl --version 2>&1 | head -2 || echo absent)"
echo "env DOCKER: $(env | grep -i docker || echo none)"
ps aux 2>/dev/null | head -20
} > "$OUT/probe6.log" 2>&1
cat "$OUT/probe6.log"
command -v chromium || command -v google-chrome || true
```

Check whether /opt is writable (for a host-mode inside.sh layout) or a user systemd/docker context exists.

```sh produces=probe7.log inputs=bin/ux-desk,tools/uxdesk/inside.sh
set -e
{
echo "opt-writable: $(test -w /opt && echo yes || echo no) $(ls -ld /opt)"
echo "systemctl-user: $(systemctl --user is-system-running 2>&1 || echo no-user-bus)"
echo "docker-context: $(docker context ls 2>&1 | head -5 || true)"
echo "unshare-U-id: $(unshare -U id 2>&1)"
echo "unshare-Ur-newuidmap: $(ls -l /etc/subuid; grep nthalk /etc/subuid)"
} > "$OUT/probe7.log" 2>&1
cat "$OUT/probe7.log"
test -w /opt
```

Check pnpm for render-build (builds only, no docker).

```sh produces=probe8.log inputs=bin/ux-desk
set -e
{
echo "pnpm: $(command -v pnpm || echo absent) $(pnpm --version 2>&1 || true)"
echo "npx: $(command -v npx || echo absent)"
ls desk/node_modules >/dev/null 2>&1 && echo "desk node_modules present" || echo "no desk node_modules"
ls -ld /mnt/ssd/games/.cache/dun-ux-prebuilt 2>&1 || echo "no prebuilt dir"
} > "$OUT/probe8.log" 2>&1
cat "$OUT/probe8.log"
command -v pnpm
```

Build the trial binaries and desk (render-build, no docker) into $OUT/prebuilt, as the runbook's once step.

```sh produces=render-build.log inputs=bin/ux-desk,desk/package.json
set -e
echo "OUT=$OUT"
mkdir -p "$OUT/prebuilt"
bin/ux-desk render-build "$OUT/prebuilt" >"$OUT/render-build.log" 2>&1
echo "render-build exit $?"
ls -lh "$OUT/prebuilt/prod/" | head -20
test -x "$OUT/prebuilt/prod/ux" && test -x "$OUT/prebuilt/prod/dun" && test -x "$OUT/prebuilt/prod/dun-acp"
```

HOST-MODE (not sandbox) trial 1: same prebuilt binaries, inside.sh with /opt paths rewritten to $OUT/host-run1, host google-chrome, goal's own old-view script, then the three budget checks. Pass = budget.jsonl and commands.jsonl produced; budget verdicts are recorded in summary.log regardless.

```sh produces=host-run1/summary.log,host-run1/browse.log,host-run1/up.log inputs=bin/ux-desk,tools/uxdesk/inside.sh,tools/uxdesk/browse.mjs,ux/goals/budgets.md
set -e
PRE="$OUT/prebuilt"
test -x "$PRE/prod/ux"
R="$OUT/host-run1"
rm -rf "$R" /tmp/w
mkdir -p "$R/opt/dun" "$R/opt/uxdesk/fixtures" "$R/home" "$R/trial"
cp -a "$PRE/prod/." "$R/opt/dun/"
cp "$PRE/prod/ux" "$R/opt/uxdesk/"
cp tools/uxdesk/browse.mjs tools/uxdesk/browser.mjs tools/uxdesk/budget.mjs tools/uxdesk/walk.mjs tools/uxdesk/inside.sh "$R/opt/uxdesk/"
cp ux/walks/play.json "$R/opt/uxdesk/"
cp -a ux/fixtures/empty "$R/opt/uxdesk/fixtures/"
sed -i "s|/opt/dun|$R/opt/dun|g; s|/opt/uxdesk|$R/opt/uxdesk|g" "$R/opt/uxdesk/inside.sh"
chmod +x "$R/opt/uxdesk/inside.sh"
export HOME="$R/home"
BPID=""
cleanup() {
  [ -n "${BPID:-}" ] && kill "$BPID" 2>/dev/null || true
  sleep 1
  pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:7477' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'dund serve' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'ux llm' | xargs -r kill 2>/dev/null || true
  sleep 1
}
trap cleanup EXIT
"$R/opt/uxdesk/inside.sh" up --play --fixture "$R/opt/uxdesk/fixtures/empty" ux/walks/play.json >"$R/up.log" 2>&1
"$R/opt/uxdesk/inside.sh" signin ux/walks/play.json >"$R/signin.log" 2>&1
nohup node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" serve --sock "$R/trial.sock" --out "$R/trial" --base http://127.0.0.1:7477 --size 1440x900 --setup /tmp/w/setup.json --chrome /usr/bin/google-chrome --profile "$R/prof" --cdp 9222 --view old >"$R/browse.log" 2>&1 &
BPID=$!
for _ in $(seq 1 300); do [ -S "$R/trial.sock" ] && break; sleep 0.2; done
test -S "$R/trial.sock"
"$PRE/prod/ux" goal script ux/goals/budgets.md old >"$R/script.txt"
: >"$R/script-failed.txt"
run_step() { echo "\$ b $*" >>"$R/script.log"; node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" "$@" >>"$R/script.log" 2>&1 || echo "FAILED: $*" >>"$R/script-failed.txt"; }
while IFS= read -r line; do [ -n "$line" ] || continue; eval "run_step $line"; done <"$R/script.txt"
node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" done "the script ended" >>"$R/script.log" 2>&1 || true
{
echo "== script failures:"; cat "$R/script-failed.txt" || true
echo "== budget.jsonl lines: $(wc -l <"$R/trial/budget.jsonl" 2>/dev/null || echo MISSING)"
echo "== commands.jsonl lines: $(wc -l <"$R/trial/commands.jsonl" 2>/dev/null || echo MISSING)"
echo "== open-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check open-to-screen -budget 100ms -click "New ask" -click "plan and write" -click "Mark as project" -log "$R/trial" || true
echo "== change-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check change-to-screen -budget 500ms -log "$R/trial" || true
echo "== flaps:"; HOME="$R/home" "$PRE/prod/ux" check flaps -window 3s -log "$R/trial" || true
echo "== proposal:"; HOME="$R/home" "$PRE/prod/ux" check proposal approved "welcome note" || true
echo "== file:"; HOME="$R/home" "$PRE/prod/ux" check file drafts/welcome.md "Welcome" || true
} >"$R/summary.log" 2>&1
cat "$R/summary.log"
test -s "$R/trial/budget.jsonl" && test -s "$R/trial/commands.jsonl"
```

HOST-MODE (not sandbox) trial 1, short HOME /tmp/dunhost1 so dund's socket path fits: same prebuilt binaries, inside.sh with /opt paths rewritten, host google-chrome, goal's own old-view script, then the three budget checks. Pass = budget.jsonl and commands.jsonl produced; verdicts recorded in summary.log regardless. Note: summary is copied to $OUT/host-run1-summary.log before the trap's cleanup (run dir itself is under /tmp).

```sh produces=host-run1-summary.log inputs=bin/ux-desk,tools/uxdesk/inside.sh,tools/uxdesk/browse.mjs,ux/goals/budgets.md
set -e
PRE="$OUT/prebuilt"
test -x "$PRE/prod/ux"
pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:7477' | xargs -r kill 2>/dev/null || true
pgrep -u "$UID" -f 'dund serve' | xargs -r kill 2>/dev/null || true
sleep 1
R=/tmp/dunhost1
rm -rf "$R" /tmp/w
mkdir -p "$R/opt/dun" "$R/opt/uxdesk/fixtures" "$R/home" "$R/trial"
cp -a "$PRE/prod/." "$R/opt/dun/"
cp "$PRE/prod/ux" "$R/opt/uxdesk/"
cp tools/uxdesk/browse.mjs tools/uxdesk/browser.mjs tools/uxdesk/budget.mjs tools/uxdesk/walk.mjs tools/uxdesk/inside.sh "$R/opt/uxdesk/"
cp ux/walks/play.json "$R/opt/uxdesk/"
cp -a ux/fixtures/empty "$R/opt/uxdesk/fixtures/"
sed -i "s|/opt/dun|$R/opt/dun|g; s|/opt/uxdesk|$R/opt/uxdesk|g" "$R/opt/uxdesk/inside.sh"
chmod +x "$R/opt/uxdesk/inside.sh"
export HOME="$R/home"
BPID=""
cleanup() {
  [ -n "${BPID:-}" ] && kill "$BPID" 2>/dev/null || true
  sleep 1
  pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:7477' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'dund serve' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'ux llm' | xargs -r kill 2>/dev/null || true
  sleep 1
}
trap cleanup EXIT
"$R/opt/uxdesk/inside.sh" up --play --fixture "$R/opt/uxdesk/fixtures/empty" ux/walks/play.json >"$R/up.log" 2>&1
"$R/opt/uxdesk/inside.sh" signin ux/walks/play.json >"$R/signin.log" 2>&1
nohup node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" serve --sock "$R/trial.sock" --out "$R/trial" --base http://127.0.0.1:7477 --size 1440x900 --setup /tmp/w/setup.json --chrome /usr/bin/google-chrome --profile "$R/prof" --cdp 9222 --view old >"$R/browse.log" 2>&1 &
BPID=$!
for _ in $(seq 1 300); do [ -S "$R/trial.sock" ] && break; sleep 0.2; done
test -S "$R/trial.sock"
"$PRE/prod/ux" goal script ux/goals/budgets.md old >"$R/script.txt"
: >"$R/script-failed.txt"
run_step() { echo "\$ b $*" >>"$R/script.log"; node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" "$@" >>"$R/script.log" 2>&1 || echo "FAILED: $*" >>"$R/script-failed.txt"; }
while IFS= read -r line; do [ -n "$line" ] || continue; eval "run_step $line"; done <"$R/script.txt"
node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" done "the script ended" >>"$R/script.log" 2>&1 || true
{
echo "== script failures:"; cat "$R/script-failed.txt" || true
echo "== budget.jsonl lines: $(wc -l <"$R/trial/budget.jsonl" 2>/dev/null || echo MISSING)"
echo "== commands.jsonl lines: $(wc -l <"$R/trial/commands.jsonl" 2>/dev/null || echo MISSING)"
echo "== open-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check open-to-screen -budget 100ms -click "New ask" -click "plan and write" -click "Mark as project" -log "$R/trial" || true
echo "== change-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check change-to-screen -budget 500ms -log "$R/trial" || true
echo "== flaps:"; HOME="$R/home" "$PRE/prod/ux" check flaps -window 3s -log "$R/trial" || true
echo "== proposal:"; HOME="$R/home" "$PRE/prod/ux" check proposal approved "welcome note" || true
echo "== file:"; HOME="$R/home" "$PRE/prod/ux" check file drafts/welcome.md "Welcome" || true
} >"$R/summary.log" 2>&1
cp "$R/summary.log" "$OUT/host-run1-summary.log" 2>/dev/null || true
cat "$R/summary.log"
test -s "$R/trial/budget.jsonl" && test -s "$R/trial/commands.jsonl"
```

HOST-MODE (not sandbox) trial 1, short HOME, self-match-safe cleanup patterns. Pass = budget.jsonl and commands.jsonl produced; the three budget verdicts and script failures are in host-runs/run1.log regardless of pass/fail.

```sh produces=host-runs/run1.log,host-runs/run1-browse.log,host-runs/run1-up.log inputs=bin/ux-desk,tools/uxdesk/inside.sh,tools/uxdesk/browse.mjs,ux/goals/budgets.md
set -e
PRE="$OUT/prebuilt"
test -x "$PRE/prod/ux"
pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:747[7]' | xargs -r kill 2>/dev/null || true
pgrep -u "$UID" -f 'dun[ d] serve' | xargs -r kill 2>/dev/null || true
sleep 1
R=/tmp/dunhost1
rm -rf "$R" /tmp/w
mkdir -p "$R/opt/dun" "$R/opt/uxdesk/fixtures" "$R/home" "$R/trial"
cp -a "$PRE/prod/." "$R/opt/dun/"
cp "$PRE/prod/ux" "$R/opt/uxdesk/"
cp tools/uxdesk/browse.mjs tools/uxdesk/browser.mjs tools/uxdesk/budget.mjs tools/uxdesk/walk.mjs tools/uxdesk/inside.sh "$R/opt/uxdesk/"
cp ux/walks/play.json "$R/opt/uxdesk/"
cp -a ux/fixtures/empty "$R/opt/uxdesk/fixtures/"
sed -i "s|/opt/dun|$R/opt/dun|g; s|/opt/uxdesk|$R/opt/uxdesk|g" "$R/opt/uxdesk/inside.sh"
chmod +x "$R/opt/uxdesk/inside.sh"
export HOME="$R/home"
BPID=""
cleanup() {
  [ -n "${BPID:-}" ] && kill "$BPID" 2>/dev/null || true
  sleep 1
  pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:747[7]' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'dun[ d] serve' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'ux l[lm]' | xargs -r kill 2>/dev/null || true
  sleep 1
}
trap cleanup EXIT
"$R/opt/uxdesk/inside.sh" up --play --fixture "$R/opt/uxdesk/fixtures/empty" ux/walks/play.json >"$R/up.log" 2>&1
"$R/opt/uxdesk/inside.sh" signin ux/walks/play.json >"$R/signin.log" 2>&1
nohup node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" serve --sock "$R/trial.sock" --out "$R/trial" --base http://127.0.0.1:7477 --size 1440x900 --setup /tmp/w/setup.json --chrome /usr/bin/google-chrome --profile "$R/prof" --cdp 9222 --view old >"$R/browse.log" 2>&1 &
BPID=$!
for _ in $(seq 1 300); do [ -S "$R/trial.sock" ] && break; sleep 0.2; done
test -S "$R/trial.sock"
"$PRE/prod/ux" goal script ux/goals/budgets.md old >"$R/script.txt"
: >"$R/script-failed.txt"
run_step() { echo "\$ b $*" >>"$R/script.log"; node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" "$@" >>"$R/script.log" 2>&1 || echo "FAILED: $*" >>"$R/script-failed.txt"; }
while IFS= read -r line; do [ -n "$line" ] || continue; eval "run_step $line"; done <"$R/script.txt"
node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" done "the script ended" >>"$R/script.log" 2>&1 || true
{
echo "== script failures:"; cat "$R/script-failed.txt" || true
echo "== budget.jsonl lines: $(wc -l <"$R/trial/budget.jsonl" 2>/dev/null || echo MISSING)"
echo "== commands.jsonl lines: $(wc -l <"$R/trial/commands.jsonl" 2>/dev/null || echo MISSING)"
echo "== open-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check open-to-screen -budget 100ms -click "New ask" -click "plan and write" -click "Mark as project" -log "$R/trial" || true
echo "== change-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check change-to-screen -budget 500ms -log "$R/trial" || true
echo "== flaps:"; HOME="$R/home" "$PRE/prod/ux" check flaps -window 3s -log "$R/trial" || true
echo "== proposal:"; HOME="$R/home" "$PRE/prod/ux" check proposal approved "welcome note" || true
echo "== file:"; HOME="$R/home" "$PRE/prod/ux" check file drafts/welcome.md "Welcome" || true
} >"$R/summary.log" 2>&1
mkdir -p "$OUT/host-runs"
cp "$R/summary.log" "$OUT/host-runs/run1.log"
cp "$R/browse.log" "$OUT/host-runs/run1-browse.log" 2>/dev/null || true
cp "$R/up.log" "$OUT/host-runs/run1-up.log" 2>/dev/null || true
cp "$R/script.log" "$OUT/host-runs/run1-script.log" 2>/dev/null || true
cat "$R/summary.log"
test -s "$R/trial/budget.jsonl" && test -s "$R/trial/commands.jsonl"
```

HOST-MODE (not sandbox) trial 2, same as run 1 with a fresh home, to confirm the script divergence repeats.

```sh produces=host-runs/run2.log,host-runs/run2-script.log inputs=bin/ux-desk,tools/uxdesk/inside.sh,tools/uxdesk/browse.mjs,ux/goals/budgets.md
set -e
PRE="$OUT/prebuilt"
test -x "$PRE/prod/ux"
pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:747[7]' | xargs -r kill 2>/dev/null || true
pgrep -u "$UID" -f 'dun[ d] serve' | xargs -r kill 2>/dev/null || true
sleep 1
R=/tmp/dunhost2
rm -rf "$R" /tmp/w
mkdir -p "$R/opt/dun" "$R/opt/uxdesk/fixtures" "$R/home" "$R/trial"
cp -a "$PRE/prod/." "$R/opt/dun/"
cp "$PRE/prod/ux" "$R/opt/uxdesk/"
cp tools/uxdesk/browse.mjs tools/uxdesk/browser.mjs tools/uxdesk/budget.mjs tools/uxdesk/walk.mjs tools/uxdesk/inside.sh "$R/opt/uxdesk/"
cp ux/walks/play.json "$R/opt/uxdesk/"
cp -a ux/fixtures/empty "$R/opt/uxdesk/fixtures/"
sed -i "s|/opt/dun|$R/opt/dun|g; s|/opt/uxdesk|$R/opt/uxdesk|g" "$R/opt/uxdesk/inside.sh"
chmod +x "$R/opt/uxdesk/inside.sh"
export HOME="$R/home"
BPID=""
cleanup() {
  [ -n "${BPID:-}" ] && kill "$BPID" 2>/dev/null || true
  sleep 1
  pgrep -u "$UID" -f 'dun-acp serve --addr 127.0.0.1:747[7]' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'dun[ d] serve' | xargs -r kill 2>/dev/null || true
  pgrep -u "$UID" -f 'ux l[lm]' | xargs -r kill 2>/dev/null || true
  sleep 1
}
trap cleanup EXIT
"$R/opt/uxdesk/inside.sh" up --play --fixture "$R/opt/uxdesk/fixtures/empty" ux/walks/play.json >"$R/up.log" 2>&1
"$R/opt/uxdesk/inside.sh" signin ux/walks/play.json >"$R/signin.log" 2>&1
nohup node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" serve --sock "$R/trial.sock" --out "$R/trial" --base http://127.0.0.1:7477 --size 1440x900 --setup /tmp/w/setup.json --chrome /usr/bin/google-chrome --profile "$R/prof" --cdp 9222 --view old >"$R/browse.log" 2>&1 &
BPID=$!
for _ in $(seq 1 300); do [ -S "$R/trial.sock" ] && break; sleep 0.2; done
test -S "$R/trial.sock"
"$PRE/prod/ux" goal script ux/goals/budgets.md old >"$R/script.txt"
: >"$R/script-failed.txt"
run_step() { echo "\$ b $*" >>"$R/script.log"; node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" "$@" >>"$R/script.log" 2>&1 || echo "FAILED: $*" >>"$R/script-failed.txt"; }
while IFS= read -r line; do [ -n "$line" ] || continue; eval "run_step $line"; done <"$R/script.txt"
node --experimental-websocket --no-warnings "$R/opt/uxdesk/browse.mjs" send --sock "$R/trial.sock" done "the script ended" >>"$R/script.log" 2>&1 || true
{
echo "== script failures:"; cat "$R/script-failed.txt" || true
echo "== budget.jsonl lines: $(wc -l <"$R/trial/budget.jsonl" 2>/dev/null || echo MISSING)"
echo "== commands.jsonl lines: $(wc -l <"$R/trial/commands.jsonl" 2>/dev/null || echo MISSING)"
echo "== open-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check open-to-screen -budget 100ms -click "New ask" -click "plan and write" -click "Mark as project" -log "$R/trial" || true
echo "== change-to-screen:"; HOME="$R/home" "$PRE/prod/ux" check change-to-screen -budget 500ms -log "$R/trial" || true
echo "== flaps:"; HOME="$R/home" "$PRE/prod/ux" check flaps -window 3s -log "$R/trial" || true
echo "== proposal:"; HOME="$R/home" "$PRE/prod/ux" check proposal approved "welcome note" || true
echo "== file:"; HOME="$R/home" "$PRE/prod/ux" check file drafts/welcome.md "Welcome" || true
} >"$R/summary.log" 2>&1
mkdir -p "$OUT/host-runs"
cp "$R/summary.log" "$OUT/host-runs/run2.log"
cp "$R/script.log" "$OUT/host-runs/run2-script.log" 2>/dev/null || true
cat "$R/summary.log"
test -s "$R/trial/budget.jsonl" && test -s "$R/trial/commands.jsonl"
```
