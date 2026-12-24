#!/usr/bin/env bash
# tools/uxdesk/inside.sh — bin/ux-desk's half inside the isolation container.
#
#   inside.sh up [WALK.json]          the person's machine, before the walk
#                                     (the walk's setup.folders: more folders
#                                     Sam has, each a repository, beside greet)
#   inside.sh walk WALK.json WxH OUT  one walk at one size into OUT
#   inside.sh up --play [--fixture DIR]… [--seed DIR]… [WALK.json]
#                                     the same machine, the stub answering
#                                     anything (bin/ux-desk play, trial);
#                                     --fixture loads a fixture (its repos
#                                     and its sessions, before the gateway
#                                     starts), --seed only its repos (record)
#   inside.sh record OUT FIXTURE…     each fixture's record.json walked, then
#                                     its sessions exported into OUT/<name>
#   inside.sh signin                  what setup.json says, done here with
#                                     the token: the model set up, the
#                                     walk's folders marked (play, trial)
#   inside.sh expose DIR              the gateway on DIR/gw.sock, its token
#                                     in DIR/token: the host's way in (play)
#
# up seeds what Sam has (the project, a repository with history), starts the
# stub AI service and the gateway (dun-acp serve, which starts dun acp and
# dund when a session needs them), all on this container's loopback, and
# writes /tmp/w/setup.json: what the walk's setup does out of sight (sign
# this browser in with the gateway's token; set up the model with the
# stub's address and key, through the gateway's own route).
#
# The binaries are the checkout's, mounted read-only at /opt/dun (dun,
# dun-acp: up installs them where the installer would) and /opt/uxdesk (the
# stub and the driver, never on PATH). Nothing here reaches the network: there is none.
set -euo pipefail
export PATH="$HOME/.local/bin:/usr/local/bin:/usr/bin:/bin"
W=/tmp/w
mkdir -p "$W"

die() { echo "inside.sh: $*" >&2; exit 1; }

# wait_port PORT: until something listens on 127.0.0.1:PORT (10 s).
wait_port() {
  for _ in $(seq 1 100); do
    (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null && return 0
    sleep 0.1 # nothing to wait on before the port is open
  done
  return 1
}

up() {
  local play="" fixtures=() seeds=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --play) play=-play; shift ;;
      --fixture) fixtures+=("$2"); shift 2 ;;
      --seed) seeds+=("$2"); shift 2 ;;
      *) break ;;
    esac
  done
  # The project, as its owner has it: a repository with a history.
  local P="$HOME/greet"
  mkdir -p "$P"
  printf '# greet\n\nPrints a greeting for the team.\n\n    go run .\n' >"$P/README.md"
  printf 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("hello, team")\n}\n' >"$P/main.go"
  printf 'module example.invalid/greet\n\ngo 1.22\n' >"$P/go.mod"
  (
    cd "$P"
    export GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Sam GIT_AUTHOR_EMAIL=sam@example.invalid GIT_COMMITTER_NAME=Sam GIT_COMMITTER_EMAIL=sam@example.invalid
    git init -q -b main
    git add README.md go.mod && GIT_AUTHOR_DATE=2026-09-01T10:00:00 GIT_COMMITTER_DATE=2026-09-01T10:00:00 git commit -qm "start greet"
    git add main.go && GIT_AUTHOR_DATE=2026-09-14T16:20:00 GIT_COMMITTER_DATE=2026-09-14T16:20:00 git commit -qm "say hello to the team"
  ) || die "could not seed the project"

  # The walk's other folders (its setup.folders: [{"name", "files": {path: text}}]).
  if [ -n "${1:-}" ] && [ -f "$1" ]; then
    node -e '
      const fs = require("fs"), path = require("path");
      const w = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
      for (const f of (w.setup && w.setup.folders) || []) {
        const d = path.join(process.env.HOME, f.name);
        for (const [p, t] of Object.entries(f.files || {})) { fs.mkdirSync(path.dirname(path.join(d, p)), { recursive: true }); fs.writeFileSync(path.join(d, p), t); }
        fs.mkdirSync(d, { recursive: true });
        console.log(d);
      }' "$1" | while read -r d; do
      (
        cd "$d"
        export GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Sam GIT_AUTHOR_EMAIL=sam@example.invalid GIT_COMMITTER_NAME=Sam GIT_COMMITTER_EMAIL=sam@example.invalid
        git init -q -b main && git add -A && GIT_AUTHOR_DATE=2026-10-02T09:00:00 GIT_COMMITTER_DATE=2026-10-02T09:00:00 git commit -qm "start $(basename "$d")"
      ) || die "could not seed $d"
    done
  fi

  local v
  v="$(/opt/dun/dun-acp version | awk '{print $2}')"
  # The fixtures: their repositories, and their sessions as dund and the
  # gateway keep them, in place before either starts (tools/ux fixture.go).
  echo '[]' >"$W/fixture-posts.json"
  if [ ${#seeds[@]} -gt 0 ]; then
    /opt/uxdesk/ux load -repos-only -home "$HOME" -posts-out "$W/fixture-posts.json" "${seeds[@]}" >&2 || die "could not seed the fixtures"
  fi
  if [ ${#fixtures[@]} -gt 0 ]; then
    /opt/uxdesk/ux load -dun-version "$v" -home "$HOME" -posts-out "$W/fixture-posts.json" "${fixtures[@]}" >&2 || die "could not load the fixtures"
  fi

  # dun-acp and the dun it manages, where the installer puts them: dun-acp
  # on PATH in ~/.local/bin, dun in dun-acp's own folder (never on PATH),
  # as `dun-acp agents install dun` leaves it.
  mkdir -p "$HOME/.local/bin" "$HOME/.local/share/dun-acp/agents/dun/$v"
  cp /opt/dun/dun-acp "$HOME/.local/bin/dun-acp"
  cp /opt/dun/dun "$HOME/.local/share/dun-acp/agents/dun/$v/dun"
  printf '{"current": "%s"}\n' "$v" >"$HOME/.local/share/dun-acp/agents/dun/managed.json"

  # A machine with history has dund running already, as a returning
  # person's does (its user service): the asks it keeps are on the desk
  # from the first look, not once a session happens to start it.
  if [ ${#fixtures[@]} -gt 0 ]; then
    (cd "$HOME" && nohup "$HOME/.local/share/dun-acp/agents/dun/$v/dun" dund serve >"$W/dund.out" 2>&1 &)
    for _ in $(seq 1 100); do [ -S "$HOME/.dun/dund.sock" ] && break; sleep 0.1; done # no event before the socket exists
    [ -S "$HOME/.dun/dund.sock" ] || die "dund did not start: $(cat "$W/dund.out")"
  fi

  # The model: the stub on this loopback, or (bin/ux-desk sim) a real one
  # through the socket the host's relay serves (UX_SIM_MODEL_SOCK): the
  # container has no network, so `ux forward` puts that socket on this
  # loopback, and the model is set up at it. The key is the host relay's,
  # never in here.
  local model_url model_name=chat-standard model_key=sk-team-7f3a
  if [ -n "${UX_SIM_MODEL_SOCK:-}" ]; then
    nohup /opt/uxdesk/ux forward -listen tcp:127.0.0.1:8200 -to "unix:$UX_SIM_MODEL_SOCK" >"$W/model-forward.log" 2>&1 &
    wait_port 8200 || die "the model's forward did not start: $(cat "$W/model-forward.log")"
    model_url="http://127.0.0.1:8200${UX_SIM_MODEL_PATH:-/v1}"
    model_name="${UX_SIM_MODEL:?UX_SIM_MODEL names the model}"
    model_key=sim-relay # the relay drops it and sets the host's
  else
    /opt/uxdesk/ux llm $play --port-file "$W/llm.addr" --log "$W/llm.log" >"$W/llm.err" 2>&1 &
    for _ in $(seq 1 50); do [ -s "$W/llm.addr" ] && break; sleep 0.1; done
    [ -s "$W/llm.addr" ] || die "the stub AI service did not start: $(cat "$W/llm.err")"
    model_url="http://$(cat "$W/llm.addr")/v1"
  fi

  # The gateway, as its service runs it: from the home, on its usual port
  # (this container's loopback, not the host's).
  # UX_DESK_DIR: the sandbox's own desk build (bin/ux-desk render), else the one built in.
  (cd "$HOME" && DUN_NO_BROWSER=1 nohup dun-acp serve --addr 127.0.0.1:7477 ${UX_DESK_DIR:+--desk "$UX_DESK_DIR"} >"$W/gateway.log" 2>&1 &)
  wait_port 7477 || die "the gateway did not start: $(cat "$W/gateway.log")"
  local token
  token="$(dun-acp token)"
  printf '{"token": "%s", "posts": [{"path": "/setup-model", "body": {"url": "%s", "key": "%s", "model": "%s"}}]}\n' \
    "$token" "$model_url" "$model_key" "$model_name" >"$W/setup.json"
}

# signin: setup.json's posts, and the walk's own, through the gateway's
# routes with its token (a browser elsewhere signs in on its own).
# (a project a fixture brings is marked already: 409 is no failure)
signin() {
  node -e '
    const fs = require("fs");
    const s = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
    const w = process.argv[2] && fs.existsSync(process.argv[2]) ? JSON.parse(fs.readFileSync(process.argv[2], "utf8")) : {};
    const fx = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
    const sub = (v) => JSON.parse(JSON.stringify(v).replace(/\$\{HOME\}/g, process.env.HOME));
    (async () => {
      for (const p of [...(s.posts || []), ...((w.setup && w.setup.posts) || []), ...fx]) {
        const r = await fetch("http://127.0.0.1:7477" + p.path, { method: "POST", headers: { authorization: "Bearer " + s.token, "content-type": "application/json" }, body: JSON.stringify(sub(p.body)) });
        if (!r.ok && !(r.status === 409 && p.path === "/projects/mark")) { console.error(p.path + ": " + r.status + " " + (await r.text())); process.exit(1); }
      }
    })();' "$W/setup.json" "${1:-}" "$W/fixture-posts.json"
}

expose() {
  local d="$1"
  nohup /opt/uxdesk/ux forward -listen "unix:$d/gw.sock" -to tcp:127.0.0.1:7477 >"$W/forward.log" 2>&1 &
  for _ in $(seq 1 50); do [ -S "$d/gw.sock" ] && break; sleep 0.1; done # nothing to wait on before the socket exists
  [ -S "$d/gw.sock" ] || die "the forward did not start: $(cat "$W/forward.log")"
  dun-acp token >"$d/token.tmp" && chmod 644 "$d/token.tmp" && mv "$d/token.tmp" "$d/token"
}

# record OUT FIXTURE…: each fixture's record.json, walked through the
# desk (the stub's fixture flows answer it), then its sessions (those in
# its repositories' folders) exported with ux export, as one would export
# a real home's.
record() {
  local out="$1"; shift
  local fx name
  for fx in "$@"; do
    name="$(basename "$fx")"
    walk "$fx/record.json" 1440x900 "$W/rec-$name" || { echo "inside.sh: the record walk of $name stopped" >&2; return 1; }
  done
  # Each walk ends on the session's last words, the page quiet after
  # them (walk.mjs): its turn is over.
  for fx in "$@"; do
    name="$(basename "$fx")"
    mkdir -p "$out/$name"
    cp "$fx/fixture.json" "$out/$name/fixture.json"
    local args=()
    for d in $(node -e 'for (const r of JSON.parse(require("fs").readFileSync(process.argv[1])).repos || []) console.log(r.dir)' "$fx/fixture.json"); do
      args+=(-workspace "$HOME/$d" -repo "$HOME/$d")
    done
    /opt/uxdesk/ux export -home "$HOME" -out "$out/$name" -rewrite "sam@laptop=sam@example.invalid" "${args[@]}" || return 1
  done
}

walk() {
  local walkfile="$1" size="$2" out="$3"
  mkdir -p "$out"
  local prof
  prof="$(mktemp -d "$W/prof-XXXX")" # a fresh browser: each size is its own arrival
  set +e
  node --experimental-websocket --no-warnings /opt/uxdesk/walk.mjs --chrome /usr/bin/chromium --profile "$prof" \
    --walk "$walkfile" --out "$out" --result "$out/.result.json" --base http://127.0.0.1:7477 --size "$size" \
    --setup "$W/setup.json" --cdp 9222 --var "HOME=$HOME"
  local rc=$?
  set -e
  # The harness's own logs, for whoever debugs a run; not in the brief.
  cp "$W/llm.log" "$out/harness-llm.log" 2>/dev/null || true
  cp "$W/gateway.log" "$out/harness-gateway.log" 2>/dev/null || true
  cp "$HOME/.dun/dund.log" "$out/harness-dund.log" 2>/dev/null || true
  return $rc
}

case "${1:-}" in
  up) shift; up "$@" ;;
  walk) shift; walk "$@" ;;
  signin) shift; signin "$@" ;;
  record) shift; record "$@" ;;
  expose) shift; expose "$@" ;;
  *) die "usage: inside.sh up [--play] [WALK.json] | walk WALK.json WxH OUT | signin [WALK.json] | expose DIR" ;;
esac
