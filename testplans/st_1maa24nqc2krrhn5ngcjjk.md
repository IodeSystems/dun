# Test plan: st_1maa24nqc2krrhn5ngcjjk

Conflict resolution is gofmt-clean across all files touched by the merged branch (both sides of each conflict).

```sh inputs=cmd/dun/childhost.go,cmd/dun/childhost_test.go,internal/harness/childhost_test.go,internal/harness/childid.go,internal/harness/childid_test.go,internal/harness/conduct.go,internal/harness/subagent.go
set -e
dirty=$(gofmt -l cmd/dun/childhost.go cmd/dun/childhost_test.go internal/harness/childhost_test.go internal/harness/childid.go internal/harness/childid_test.go internal/harness/conduct.go internal/harness/subagent.go)
test -z "$dirty"
echo gofmt-clean
```
