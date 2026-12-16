# Test plan: st_1m9zad96tbtr7ftdz01wpa

The tree must be gofmt-clean (fmtcheck.TestTreeIsGofmtClean): the change touches
internal/cron, internal/dund, proto, cmd/dun and internal/harness/loop.go, and
the earlier plan's acpgw drive-by premise is gone — base landed the same fix.
This block runs the suite's own guard and lists anything gofmt would still
change.

```sh produces=fmt.log
go test ./fmtcheck -run TestTreeIsGofmtClean -count=1 -v > "$OUT/fmt.log" 2>&1
echo "--- gofmt -l over the whole tree (empty = clean):" >> "$OUT/fmt.log"
gofmt -l . >> "$OUT/fmt.log" 2>&1
echo "exit=$?" >> "$OUT/fmt.log"
cat "$OUT/fmt.log"
```