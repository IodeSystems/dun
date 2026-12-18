# Test plan: st_1ma4axf8f9n77wj1h2x7v0

What the host's shared GOMODCACHE resolves offline for `github.com/iodesystems/gwag/v2` and
`github.com/danielgtaylor/huma/v2`, at which versions, and what the bind must therefore pin.

Environment recon: where the shared cache is, which versions of the two modules it holds with a
full `.mod` + `.zip` (a `.info` alone is not resolvable), and whether `vendor/` is present.
Nothing is mutated.

```sh inputs=go.mod
set -eu
echo "== go env =="
go env GOMODCACHE GOPROXY GOFLAGS GOSUMDB
MC=$(go env GOMODCACHE)
[ -d vendor ] && echo "vendor present: $(du -sh vendor | cut -f1)" || echo "vendor ABSENT"
for m in github.com/iodesystems/gwag/v2 github.com/danielgtaylor/huma/v2; do
  d="$MC/cache/download/$m/@v"
  echo "== $m =="
  [ -d "$d" ] || { echo "ABSENT"; continue; }
  for f in "$d"/*.zip; do
    [ -e "$f" ] || continue
    v=$(basename "$f" .zip)
    s=""; [ -f "$d/$v.mod" ] || s="$s no-.mod"; [ -f "$d/$v.info" ] || s="$s no-.info"
    echo "  $v${s:+ (INCOMPLETE:$s )}"
  done
  echo "  version list the proxy last served: $(tr '\n' ' ' < "$d/list" 2>/dev/null)"
done
```

Cache status of every module gwag v2.11.0 requires, with the `!`-escaping Go applies to capital
letters in module paths (module paths are stored lowercased-with-`!`, so an unescaped lookup of
`github.com/IodeSystems/...` finds nothing and reads as a gap that is not there). Only problems
are printed.

```sh inputs=go.mod
set -eu
MC=$(go env GOMODCACHE); DL="$MC/cache/download"
esc() { printf '%s' "$1" | sed 's/\([A-Z]\)/!\L\1/g'; }
check() {
  d="$DL/$(esc "$1")/@v"
  if [ ! -d "$d" ]; then echo "  ABSENT-DIR  $1 $2"; return 0; fi
  [ -f "$d/$2.mod" ] || echo "  NO-MOD     $1 $2"
  [ -f "$d/$2.zip" ] || echo "  NO-ZIP     $1 $2"
  return 0
}
G="$DL/github.com/iodesystems/gwag/v2/@v/v2.11.0.mod"
echo "== gwag v2.11.0 go.mod: go directive and huma pin =="
grep -E '^(go |module )' "$G"; grep -n 'huma' "$G"
echo "== every module gwag v2.11.0 requires: problems only =="
awk '/^require \(/{r=1;next}/^\)/{r=0}r&&NF{print $1" "$2}' "$G" | sort -u | while read -r m v; do check "$m" "$v"; done
echo "== end (nothing between the headers = every require fully cached) =="
```

The decisive measurement: an offline build (`GOPROXY=off GOSUMDB=off`) of a library importing
`gwag/v2/gw/gat`, the `gw` root package (the one gwag package that imports mcp-go), and huma
alone, from a minimal seed with no dun pins. A library package, so `go build ./...` compiles
without writing a binary named after the package directory.

```sh inputs=go.mod
set -eu
ROOT=$(pwd)
export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod
S=$(mktemp -d "$ROOT/.spike-bind.XXXXXX"); trap 'rm -rf "$S"' EXIT
cd "$S"
build() { go build ./... >/dev/null 2>&1 && echo "  BUILD OK" || echo "  BUILD FAILED"; }
hdr() { printf '\n== %s ==\n' "$1"; }
cat > go.mod <<'EOF'
module spike.local/bind

go 1.27.5

require (
	github.com/iodesystems/gwag/v2 v2.11.0
	github.com/danielgtaylor/huma/v2 v2.41.0
)
EOF
mkdir -p lib
hdr "gwag v2.11.0 + huma v2.41.0, import gw/gat"
printf 'package spike\n\nimport _ "github.com/iodesystems/gwag/v2/gw/gat"\n' > lib/lib.go; build
hdr "same seed, import gw root (gwag's mcp-go importer)"
printf 'package spike\n\nimport _ "github.com/iodesystems/gwag/v2/gw"\n' > lib/lib.go; build
hdr "same + mcp-go seeded to v1.6.0 (the newest fully cached mcp-go)"
printf '\nrequire github.com/mark3labs/mcp-go v1.6.0\n' >> go.mod; build
hdr "huma v2.41.0 alone (fallback candidate)"
rm -rf lib; mkdir -p lib
printf 'package spike\n\nimport _ "github.com/danielgtaylor/huma/v2"\n' > lib/lib.go
cat > go.mod <<'EOF'
module spike.local/bind

go 1.27.5

require github.com/danielgtaylor/huma/v2 v2.41.0
EOF
build
hdr "huma v2.40.0 alone (the version gwag v2.11.0 itself pins)"
sed -i 's|v2.41.0|v2.40.0|' go.mod; build
cd "$ROOT"; rm -rf "$S"
echo "tree clean: $([ -z "$(git status --porcelain | grep -v '^?? testplans/')" ] && echo yes || echo no)"
```

The same pair inside a module seeded with dun's OWN pins — the MVS the real bind faces, and the
reason a naive offline `go get` failed for pion: dun's higher pins keep selection on versions the
cache holds. Prints the selected versions, how many packages `gw/gat` drags in, and the exported
symbol surface a contract subtask would import.

```sh inputs=go.mod
set -eu
ROOT=$(pwd)
export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod
S=$(mktemp -d "$ROOT/.spike-seed.XXXXXX"); trap 'rm -rf "$S"' EXIT
cd "$S"
sed 's|^module github.com/iodesystems/dun$|module spike.local/dunseed|' "$ROOT/go.mod" > go.mod
printf '\nrequire (\n\tgithub.com/iodesystems/gwag/v2 v2.11.0\n\tgithub.com/danielgtaylor/huma/v2 v2.41.0\n)\n' >> go.mod
mkdir -p lib && printf 'package spike\n\nimport (\n\t_ "github.com/danielgtaylor/huma/v2"\n\t_ "github.com/iodesystems/gwag/v2/gw/gat"\n)\n' > lib/lib.go
echo "== offline build, dun-seeded =="
go build ./... >/dev/null 2>&1 && echo "  BUILD OK" || echo "  BUILD FAILED"
echo "== selected versions (go list -m all) =="
go list -m all 2>/dev/null | grep -E 'gwag|huma|mcp-go|graphql-go' || true
echo "== who requires mcp-go, and at what (go mod graph) =="
go mod graph 2>/dev/null | grep 'mark3labs/mcp-go@' || true
echo "== gw/gat dependency count =="
go list -deps github.com/iodesystems/gwag/v2/gw/gat 2>/dev/null | wc -l
echo "== gwag packages gw/gat pulls in =="
go list -deps github.com/iodesystems/gwag/v2/gw/gat 2>/dev/null | grep 'gwag/v2/gw' || true
echo "== gw/gat exported API (go doc -all) =="
go doc -all github.com/iodesystems/gwag/v2/gw/gat 2>/dev/null | grep -E '^(func|type|var|const) '
echo "== gw/gat exported symbol count =="
go doc -all github.com/iodesystems/gwag/v2/gw/gat 2>/dev/null | grep -cE '^(func|type|var|const) '
cd "$ROOT"; rm -rf "$S"
```

The bind's second half is `make setup`, i.e. an offline `go mod vendor`. Ordering matters: vendor
refuses until go.sum has entries, and the resolve step writes them from cache. Resolve → vendor →
build with the vendor tree, all offline, and print the go.sum lines the bind has to add.

```sh inputs=go.mod
set -eu
ROOT=$(pwd)
export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod
S=$(mktemp -d "$ROOT/.spike-vendor.XXXXXX"); trap 'rm -rf "$S"' EXIT
cd "$S"
sed 's|^module github.com/iodesystems/dun$|module spike.local/dunseed|' "$ROOT/go.mod" > go.mod
printf '\nrequire (\n\tgithub.com/iodesystems/gwag/v2 v2.11.0\n\tgithub.com/danielgtaylor/huma/v2 v2.41.0\n)\n' >> go.mod
mkdir -p cmd/app && printf 'package main\n\nimport (\n\t_ "github.com/danielgtaylor/huma/v2"\n\t_ "github.com/iodesystems/gwag/v2/gw/gat"\n)\n\nfunc main() {}\n' > cmd/app/main.go
echo "== resolve (writes go.sum from cache): $(go build ./... 2>&1 | head -3; echo "go.sum lines: $(wc -l < go.sum)") =="
echo "== go mod vendor, offline =="
go mod vendor 2>&1 | head -5 || true
echo "  vendor files: $(find vendor -type f 2>/dev/null | wc -l), size: $(du -sh vendor 2>/dev/null | cut -f1)"
echo "  gat vendored: $([ -d vendor/github.com/iodesystems/gwag/v2/gw/gat ] && echo yes || echo no); huma vendored: $([ -d vendor/github.com/danielgtaylor/huma/v2 ] && echo yes || echo no)"
echo "== build with the vendor tree =="
go build ./... >/dev/null 2>&1 && echo "  BUILD OK with vendor/" || echo "  BUILD FAILED with vendor/"
echo "== go.sum entries the bind adds =="
grep -E 'gwag|danielgtaylor/huma|mark3labs/mcp-go' go.sum || true
cd "$ROOT"; rm -rf "$S"
```

The one conditional on the answer: gwag's own pin of mcp-go (v1.5.0) has no zip in the cache, so
`gw` root resolves only because another module in dun's graph lifts mcp-go to a cached version.
Fresh scratch per seed, so the second run is a fresh resolution and not a go.sum carried over.

```sh inputs=go.mod
set -eu
ROOT=$(pwd)
export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod
for seed in with-raglit without-raglit; do
  S=$(mktemp -d "$ROOT/.spike-mcp.XXXXXX"); cd "$S"
  sed 's|^module github.com/iodesystems/dun$|module spike.local/dunseed|' "$ROOT/go.mod" > go.mod
  [ "$seed" = without-raglit ] && sed -i '/iodesystems\/raglit/d' go.mod
  printf '\nrequire (\n\tgithub.com/iodesystems/gwag/v2 v2.11.0\n\tgithub.com/danielgtaylor/huma/v2 v2.41.0\n)\n' >> go.mod
  mkdir -p lib && printf 'package spike\n\nimport _ "github.com/iodesystems/gwag/v2/gw"\n' > lib/lib.go
  printf '%s: ' "$seed"
  go build ./... >/dev/null 2>&1 && echo "BUILD OK" || echo "BUILD FAILED (mcp-go v1.5.0 has no zip in the cache)"
  cd "$ROOT"; rm -rf "$S"
done
```

The spike mutates nothing in the checkout: every experiment runs in a scratch module under the checkout root and is removed. This removes the leftovers an earlier exploratory block left behind (its `mktemp` variable was reassigned, so only the last scratch was trapped) and asserts the tree is clean apart from this plan file.

```sh
set -eu
rm -rf .spike-*
echo "leftover spike dirs: $(ls -d .spike-* 2>/dev/null | wc -l)"
DIRTY=$(git status --porcelain | grep -v '^?? testplans/' || true)
echo "tree dirty apart from the testplan: ${DIRTY:-(clean)}"
test -z "$DIRTY"
```
