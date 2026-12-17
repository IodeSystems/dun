# Test plan: st_1m9kvat1a92sbn2hb9tf45

Measure `dun` package init cost for a representative short command (`dun -version`, the shortest exit path, same linked binary as every subcommand including dunctl). Builds the binary, runs it with `GODEBUG=inittrace=1`, and summarizes per-package init time: top 25 packages plus the total, to `out/top25.txt`.

```sh
set -e
go build -o /tmp/dun-inittrace ./cmd/dun
set +e
GODEBUG=inittrace=1 /tmp/dun-inittrace -version 2> "$OUT/inittrace.log"
set -e
grep -E "ms of [0-9]+ (functions|methods)" "$OUT/inittrace.log" | awk '{print $1, $NF, $0}' | head -0  # noop
# Sum per package and show top 20 by time.
awk '
/^\(internal\/runtime/ { next }
{
  # lines look like: "  14.2ms (+14.2ms) @0x... github.com/x/y.init, ..."
  t=$1; sub(/ms$/,"",t)
  # package = field before ".init" / ".init."
  n=0; for(i=1;i<=NF;i++) if($i ~ /\.init/) { pkg=$i; sub(/\..*$/,"",pkg); break }
  if(pkg=="") pkg="(unknown)"
  s[pkg]+=t; c[pkg]++
}
END { for(p in s) printf "%8.1f ms  %3d funcs  %s\n", s[p], c[p], p }
' "$OUT/inittrace.log" | sort -rn | head -25 > "$OUT/top25.txt"
cat "$OUT/top25.txt"
echo "---- total init time ----"
grep -oE "^ +[0-9.]+ms \+" "$OUT/inittrace.log" | awk '{t=$1; sub(/ms/,"",t); s+=t} END {printf "%.1f ms\n", s}'
```

```sh
head -30 "$OUT/inittrace.log"; echo ====; grep -c "ms" "$OUT/inittrace.log"
```

Parse the inittrace log (format `init <pkg> @<t> ms, <clock> ms, ...`): rank packages by init clock, top 25 to `out/top25.txt`, plus the total init clock and the count of packages over 0.5 ms.

```sh
set -e
# Format is: init <pkg> @<t> ms, <clock> ms, <bytes> bytes, <n> allocs
awk '{
  line=$0; sub(/^init /,"",line); n=index(line," @")
  pkg=substr(line,1,n-1); rest=substr(line,n+2)
  split(rest,a,","); t=a[2]; gsub(/[^0-9.]/,"",t)
  printf "%8.3f  %s\n", t, pkg
}' "$OUT/inittrace.log" | sort -rn | head -25 > "$OUT/top25.txt"
cat "$OUT/top25.txt"
echo "---- total init clock ----"
awk '{line=$0; sub(/^init /,"",line); n=index(line," @"); rest=substr(line,n+2); split(rest,a,","); t=a[2]; gsub(/[^0-9.]/,"",t); s+=t} END {printf "%.1f ms\n", s}' "$OUT/inittrace.log"
echo "---- packages with init >= 0.5 ms ----"
awk '{line=$0; sub(/^init /,"",line); n=index(line," @"); pkg=substr(line,1,n-1); rest=substr(line,n+2); split(rest,a,","); t=a[2]; gsub(/[^0-9.]/,"",t); if(t>=0.5) printf "%8.3f  %s\n", t, pkg}' "$OUT/inittrace.log" | sort -rn | wc -l
```

```sh
set -e
{
for p in github.com/santhosh-tekuri/jsonschema/v6 github.com/alecthomas/chroma/v2/lexers github.com/alecthomas/chroma/v2/styles github.com/danielgtaylor/huma/v2; do
  echo "===== go mod why -m $(echo $p | sed 's|/v[0-9]*$||; s|github.com/alecthomas/chroma/v2|github.com/alecthomas/chroma/v2|') ====="
done
} >/dev/null
# go mod why needs module paths: find modules for each package
{
echo "===== jsonschema: who imports it ====="
go mod why -m github.com/santhosh-tekuri/jsonschema/v6
echo
echo "===== chroma v2 (direct dep) importers within module graph ====="
go mod why -m github.com/alecthomas/chroma/v2
echo
echo "===== huma v2 importers ====="
go mod why -m github.com/danielgtaylor/huma/v2
} > "$OUT/whymod.txt" 2>&1
cat "$OUT/whymod.txt"
```

```sh
set -e
{
echo "===== who imports internal/dundapi (within dun) ====="
go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./... 2>/dev/null | grep -E "dun/internal/dundapi" | grep -v "^github.com/iodesystems/dun/internal/dundapi"
echo
echo "===== who in dun imports gwag/gw/gat ====="
go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./... 2>/dev/null | grep "gwag/v2/gw/gat" | grep -v "^github.com/iodesystems/gwag"
echo
echo "===== dun packages importing chroma/lexers or chroma/styles ====="
go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./... 2>/dev/null | grep -E "chroma/v2/(lexers|styles) " | grep -v "^github.com/alecthomas"
echo
echo "===== chroma/v2 root (styles/lexers) importers among deps ====="
go list -f '{{.ImportPath}}: {{join .Imports " "}}' github.com/iodesystems/bubbleteandmd/... 2>/dev/null | grep chroma || echo "(none in bubbleteandmd)"
echo
echo "===== cmd/dun -> dundapi confirmed ====="
go list -f '{{join .Imports "\n"}}' ./cmd/dun | grep -E "dundapi|tui$" || true
} > "$OUT/importpaths.txt" 2>&1
cat "$OUT/importpaths.txt"
```

```sh
set -e
# Compact: one line per dun package that imports a heavy package, naming the heavy import.
go list -f '{{.ImportPath}} {{join .Imports " "}}' ./... 2>/dev/null \
 | grep -E "(chroma/v2|santhosh-tekuri|danielgtaylor/huma|gwag/v2/gw/gat)" \
 | awk '{ip=$1; for(i=2;i<=NF;i++) if($i ~ /chroma\/v2|santhosh-tekuri|danielgtaylor\/huma|gwag\/gw\/gat/) print ip " -> " $i}' \
 | sort -u > "$OUT/heavyimporters.txt"
cat "$OUT/heavyimporters.txt"
echo "===== dundapi import chain from cmd/dun ====="
grep -o "github.com/iodesystems/dun/internal/dundapi" "$OUT/heavyimporters.txt" || true
echo "===== does cmd/dun import internal/tui directly? ====="
go list -f '{{join .Imports "\n"}}' ./cmd/dun | grep -x "github.com/iodesystems/dun/internal/tui" && echo YES || echo NO
echo "===== does cmd/dun import internal/dundcli? ====="
go list -f '{{join .Imports "\n"}}' ./cmd/dun | grep -x "github.com/iodesystems/dun/internal/dundcli" && echo YES || echo NO
echo "===== dundapi: who does it import among heavy ====="
go list -f '{{join .Imports "\n"}}' ./internal/dundapi | grep -E "huma|gwag|jsonschema|kin-openapi" || echo "(no direct huma/gwag/jsonschema import?)"
```
