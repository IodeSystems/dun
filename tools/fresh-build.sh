#!/usr/bin/env bash
# make fresh-build: build this tree on a FRESH Ubuntu, from the instructions
# alone (README "Build from source"): apt-get install make git, then make
# doctor FIX=1, make build and make webapp. Proves the instructions are whole:
# nothing from this machine's toolchain reaches the container, only the source.
#
# Usage: tools/fresh-build.sh [image]   (default ubuntu:24.04)
#   TEST=1 also runs make test. CPUS (default 4) and MEM (default 8g) bound the
#   container. Needs docker (rootless is fine).
set -euo pipefail
cd "$(dirname "$0")/.."

IMAGE=${1:-ubuntu:24.04}
CPUS=${CPUS:-4}
MEM=${MEM:-8g}
TEST=${TEST:-0}

# The tree as git sees it (tracked, plus untracked files not ignored), so an
# uncommitted change is tested too; no node_modules, dist or build output.
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT
git ls-files -z -co --exclude-standard | tar -C . --null -T - -cf "$src/src.tar"

echo "fresh-build: $IMAGE, $CPUS cpus, $MEM (TEST=$TEST)"
docker run --rm -i --cpus "$CPUS" --memory "$MEM" \
	-e TEST="$TEST" -v "$src/src.tar:/src.tar:ro" "$IMAGE" bash -euo pipefail <<'EOF'
step() { printf '\n=== %s\n' "$*"; }
step "README bootstrap: apt-get install make git"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q >/dev/null && apt-get install -y -q --no-install-recommends make git >/dev/null
mkdir -p /src && tar -C /src -xf /src.tar && cd /src
# A source build stamps its version from git; give the copy a repo.
git init -q && git -c user.email=b@b -c user.name=b add -A >/dev/null && git -c user.email=b@b -c user.name=b commit -qm fresh

step "make doctor FIX=1"
make doctor FIX=1
export PATH=$PATH:/usr/local/go/bin:/usr/local/node/bin

step "make build"
make build
./dun --version

step "make webapp"
make webapp
test -f internal/dundapi/webdist/index.html && echo "webdist ok"

if [ "$TEST" = 1 ]; then
	step "make test"
	make test
fi
step "fresh-build: ok"
EOF
