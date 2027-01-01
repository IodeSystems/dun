# Test plan: st_1mb85dq4145vbh452avqx6

Reproduce TestConcurrentResumeStartsOneEngine under -race: 6 processes in parallel, -count=100 each (600 runs), as the issue describes. Look for the "no such session" failure and any data race.

```sh
mkdir -p /tmp/resume-repro
for i in 1 2 3 4 5 6; do
  go test -race -count=100 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/resume-repro/run$i.log 2>&1 &
done
wait
status=0
grep -l 'FAIL\|no such session\|DATA RACE' /tmp/resume-repro/*.log && status=1 || true
grep -h 'no such session' /tmp/resume-repro/*.log | sort | uniq -c || true
grep -h '^ok\|^FAIL' /tmp/resume-repro/*.log || true
grep -h -A5 'DATA RACE' /tmp/resume-repro/*.log | head -40 || true
exit $status
```

Heavier reproduction: full internal/dund under -race in the background plus six parallel -race -count=1000 runs of TestConcurrentResumeStartsOneEngine (6000 runs). Look for "no such session" or a data race.

```sh
mkdir -p /tmp/resume-repro2
go test -race -count=1 ./internal/dund/ > /tmp/resume-repro2/full.log 2>&1 &
fullpid=$!
for i in 1 2 3 4 5 6; do
  go test -race -count=1000 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/resume-repro2/run$i.log 2>&1 &
done
wait
status=0
grep -l 'FAIL\|no such session\|DATA RACE' /tmp/resume-repro2/*.log && status=1 || true
grep -h 'no such session' /tmp/resume-repro2/*.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/resume-repro2/*.log || true
grep -h -A8 'DATA RACE' /tmp/resume-repro2/*.log | head -60 || true
exit $status
```

Inspect leftover logs from the timed-out heavy run: any "no such session" failure or data race recorded before the kill?

```sh
set -o pipefail
ls -l /tmp/resume-repro2/ 2>/dev/null || echo 'no dir'
grep -h 'no such session' /tmp/resume-repro2/*.log 2>/dev/null | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/resume-repro2/*.log 2>/dev/null || true
grep -h -B2 -A20 'no such session' /tmp/resume-repro2/*.log 2>/dev/null | head -60 || true
test -n "$(ls /tmp/resume-repro2/*.log 2>/dev/null)"
```

Single-process -race -count=10000 of TestConcurrentResumeStartsOneEngine (10000 runs) to sample scheduling interleavings.

```sh
go test -race -count=10000 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/stress.log 2>&1
status=$?
grep -h 'no such session' /tmp/stress.log | sort | uniq -c || true
grep -h -A8 'DATA RACE' /tmp/stress.log | head -60 || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/stress.log || true
exit $status
```

Run TestConcurrentResumeStartsOneEngine -race -count=2000 under GOMAXPROCS=1 and GOMAXPROCS=2.

```sh
GOMAXPROCS=1 go test -race -count=2000 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/g1.log 2>&1
status1=$?
grep -h 'no such session' /tmp/g1.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/g1.log || true
GOMAXPROCS=2 go test -race -count=2000 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/g2.log 2>&1
status2=$?
grep -h 'no such session' /tmp/g2.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/g2.log || true
exit $((status1 + status2))
```

Instrumented stress: 6 parallel -race -count=100 runs with DIAG logging on the taken-not-member return.

```sh
for i in 1 2 3 4 5 6; do
  go test -race -count=100 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/diag$i.log 2>&1 &
done
wait
status=0
grep -l 'FAIL' /tmp/diag*.log && status=1 || true
grep -h 'DIAG' /tmp/diag*.log | sort | uniq -c || true
grep -h 'no such session' /tmp/diag*.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/diag*.log || true
exit $status
```

Run a subset of dund tests including TestConcurrentResumeStartsOneEngine with DIAG instrumentation.

```sh
go test -race -count=1 -run 'TestConcurrentResumeStartsOneEngine|TestCreate|TestOnlyMembers' -v ./internal/dund/ > /tmp/diagfull.log 2>&1
status=$?
grep -h 'DIAG\|no such session' /tmp/diagfull.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL\|--- PASS' /tmp/diagfull.log || true
exit $status
```

Load reproduction: full internal/dund -race (bounded by timeout 240) in background while six parallel -race -count=100 runs of the concurrent-resume test run.

```sh
timeout 240 go test -race -count=1 ./internal/dund/ > /tmp/load-full.log 2>&1 &
loadpid=$!
for i in 1 2 3 4 5 6; do
  go test -race -count=100 -run '^TestConcurrentResumeStartsOneEngine$' ./internal/dund/ > /tmp/load$i.log 2>&1 &
done
wait
status=0
grep -l 'FAIL' /tmp/load*.log && status=1 || true
grep -h 'no such session' /tmp/load*.log | sort | uniq -c || true
grep -h '^ok\|^FAIL\|--- FAIL' /tmp/load*.log || true
exit $status
```
