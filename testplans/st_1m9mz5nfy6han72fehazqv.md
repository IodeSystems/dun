# Test plan: st_1m9mz5nfy6han72fehazqv

Environment recon: Go env, GOMODCACHE warmth, whether pion is pre-cached. Sets up the three spike questions (vendor from warm cache, offline go get of a NEW module, readable vendored sources).

```sh inputs=go.mod
set -eu
echo "== go env =="
go env GOMODCACHE GOPROXY GOSUMDB GOFLAGS GONOSUMDB GOPATH
MC=$(go env GOMODCACHE)
echo "== cache size =="
du -sh "$MC"
echo "== cached module zips =="
find "$MC/cache/download" -name '*.zip' | wc -l
if [ -d "$MC/cache/download/github.com/pion" ]; then echo "pion: present"; ls "$MC/cache/download/github.com/pion"; else echo "pion: ABSENT from cache"; fi
if [ -d "$MC/cache/download/github.com/iodesystems" ]; then echo "iodesystems: present"; ls "$MC/cache/download/github.com/iodesystems"; else echo "iodesystems: ABSENT"; fi
```

Q(a): `go mod vendor` with GOPROXY=off from the warm cache — does it succeed, and what is the vendor dir's size and file count (the repo-bloat cost of committing it vs generating in setup)? Tree is left clean (vendor removed).

```sh inputs=go.mod,go.sum
set -eu
# GOPROXY=off forces resolution strictly from GOMODCACHE; must not touch network.
GOPROXY=off GOFLAGS=-mod=mod go mod vendor
echo "== vendor size =="
du -sh vendor
du -sb vendor | cut -f1
find vendor -type f | wc -l
echo "== spot check: a vendored dependency =="
ls vendor/github.com/ | head -20
# leave the tree clean: the spike decides the mechanism, it does not commit vendor/
rm -rf vendor
DIRTY=$(git status --porcelain | grep -v '^?? testplans/' || true)
test -z "$DIRTY"
echo "tree clean after spike (apart from this testplan file)"
```

Q(b): can a session add a NEW module (pion/webrtc) offline — GOPROXY=off + GOSUMDB=off, go.sum written from cached .mod/.zip, and the program builds? Decides whether "add SDK offline" is achievable at all.

```sh inputs=go.mod
set -eu
MC=$(go env GOMODCACHE)
echo "== cached pion/webrtc versions =="
ls "$MC/cache/download/github.com/pion/webrtc/v4/@v" 2>/dev/null || ls "$MC/cache/download/github.com/pion/webrtc/@v" 2>/dev/null || echo "no @v dir found"
echo "== what versions of pion's missing deps are cached? =="
for m in golang.org/x/net golang.org/x/sys golang.org/x/time golang.org/x/crypto golang.org/x/text; do
  d="$MC/cache/download/$m/@v"
  if [ -d "$d" ]; then echo "$m: $(ls "$d" | grep -E '\.zip$' | sed 's/\.zip$//' | tr '\n' ' ')"; else echo "$m: ABSENT"; fi
done
echo "== what dun itself pins =="
grep -E 'golang.org/x/(net|sys|time|crypto|text) ' go.mod || true
echo "== all cached pion module@version zips =="
find "$MC/cache/download/github.com/pion" -name '*.zip' | sed "s|$MC/cache/download/||; s|/@v/|@|; s|\.zip$||" | sort
echo "== scratch module: seeded-closure offline go get =="
# Naive `go get pion@V` with GOPROXY=off fails: MVS wants the EXACT minimal dep
# versions from pion's go.mod (x/net v0.50.0 etc.), which are not cached. The
# cache holds higher versions (dun's pins). Seeding those as requires keeps
# MVS inside the cache. This is the recipe the setup task must document.
ROOT=$(pwd)
rm -rf "$ROOT"/.spike-scratch.*
SCRATCH=$(mktemp -d "$ROOT/.spike-scratch.XXXXXX")
trap 'rm -rf "$SCRATCH"' EXIT
cd "$SCRATCH"
cat > main.go <<'EOF'
package main

import (
	"fmt"

	"github.com/pion/webrtc/v4"
)

func main() { fmt.Printf("%T\n", webrtc.Configuration{}) }
EOF
cat > go.mod <<'EOF'
module spike.local/scratch

go 1.26

require (
	github.com/pion/webrtc/v4 v4.2.29
	golang.org/x/crypto v0.59.0
	golang.org/x/net v0.63.0
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.44.0
	golang.org/x/time v0.16.0
)
EOF
GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod go get github.com/pion/webrtc/v4@v4.2.29
echo "== go.sum written from cache? =="
wc -l go.sum
head -4 go.sum
echo "== build offline =="
GOPROXY=off GOSUMDB=off go build ./...
echo "BUILD OK with GOPROXY=off"
cd "$ROOT"
rm -rf "$SCRATCH"
DIRTY=$(git status --porcelain | grep -v '^?? testplans/' || true)
test -z "$DIRTY"
echo "scratch removed, tree clean"
```

Q(c): vendored sources are inside the checkout (vendor/), so relative-path file reads work — unlike GOMODCACHE, which session file tools refuse. Tree left clean.

```sh inputs=go.mod,go.sum
set -eu
ROOT=$(pwd)
GOPROXY=off GOFLAGS=-mod=mod go mod vendor
# vendor/ is inside the checkout: relative-path reads work (the module cache,
# by contrast, is outside and session file tools refuse absolute paths there).
F=vendor/github.com/iodesystems/agentkit/mcpmgr/manager.go
if [ ! -f "$F" ]; then F=$(find vendor/github.com/iodesystems/agentkit -name '*.go' | head -1); fi
echo "reading vendored source at relative path: $F"
head -3 "$F"
test -s "$F"
rm -rf vendor
DIRTY=$(git status --porcelain | grep -v '^?? testplans/' || true)
test -z "$DIRTY"
echo "vendor removed, tree clean"
```
