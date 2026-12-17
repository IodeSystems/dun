# Test plan: st_1m9ngv7wp96n70cq7a3k2k

The tree is gofmt-clean after the same-change `gofmt -w` the plan allows when base arrives dirty: `gofmt -l .` lists nothing.

```sh
set -e
out=$("$(go env GOROOT)/bin/gofmt" -l .)
echo "$out"
[ -z "$out" ]
```

The guard can fail: with a planted misformatted file, `gofmt -l .` is non-empty (TestTreeIsGofmtClean would refuse); after removing it, the tree is clean again.

```sh
set -e
printf 'package planted\nfunc  F( ) int { return 1 }\n' > zzz_planted.go
out=$("$(go env GOROOT)/bin/gofmt" -l .)
echo "planted: $out"
[ -n "$out" ]
rm -f zzz_planted.go
out=$("$(go env GOROOT)/bin/gofmt" -l .)
[ -z "$out" ]
```

The suite guard itself: `TestTreeIsGofmtClean` passes on this tree (positive case) and its planted-file self-proof runs inside it.

```sh
set -e
go test -count=1 -v ./tools/fmtcheck/
```
