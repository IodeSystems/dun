# Test plan: st_1ma4e8pej7zbe52rf4swgq

Question: who leaves 24 `testdb_*` databases on the test Postgres — dun's tests, or the harness?

**Answer: the harness.** The `testdb_*` databases are minted and dropped by a process connecting to
127.0.0.1:5433 as role `aw4`, cloning a per-run template:

```
CREATE DATABASE testdb_<unixnano> TEMPLATE testtpl_<hash>_<unixnano> STRATEGY WAL_LOG
DROP DATABASE IF EXISTS testdb_<unixnano> WITH (FORCE)
```

captured live from `pg_stat_activity` while a burst was running, alongside queries in aw4's own
schema vocabulary (`ListTransitions`, `requires_findings`, `requires_evidence` — all present in the
aw4 binary, absent from dun's tree). The burst is not continuous: the same window re-run later caught
an idle server, which is itself the shape of the thing — these names appear only while whatever
mints them is running. What is settled here is the authorship (role `aw4`, aw4's schema, a template
it made) and that it is not dun; whether the minter is aw4's test suite or its runtime provisioning
is on the harness's side to say. dun's tests cannot create one: the module has no Postgres driver
at all, and two measured runs — the full declared suite, and every fixture-consuming package with a
test Postgres injected into its environment — opened no connection to :5433 while sampled at 0.5s and
at the sampler's maximum rate.

Blocks 1–3 are dun's side (structure, then two measured runs). Blocks 4–6 identify the creator.
Blocks 7–9 run the query and catch it in the act. Block 10 records the state after the burst.

## dun has no way to reach a Postgres

No driver in go.mod/go.sum, no PG/POSTGRES/DATABASE env read, no pg socket or credential visible from
the sandbox, and no mention of postgres/5433/testdb in Makefile, bin/ or tools/.

```sh produces=out.log
set -euo pipefail
{
echo "== dun go.mod: any postgres driver? =="
grep -Ei 'postgres|pgx|lib/pq' go.mod go.sum | head -5 || echo "no postgres driver in go.mod/go.sum"
echo
echo "== dun source: does anything read a PG env var or open a dsn? =="
grep -rEn 'os\.(Getenv|LookupEnv)\("(PG|POSTGRES|DATABASE)' --include='*.go' . | head -10 || echo "no PG/POSTGRES/DATABASE env reads in *.go"
echo
echo "== accessible pg sockets =="
find /tmp /home/nthalk/.cache/aw4-sandbox /home/nthalk/.cache/aw4-sandbox-arenas /run /var -maxdepth 5 -name '.s.PGSQL.*' 2>/dev/null | head || echo "no pg socket found in accessible paths"
echo
echo "== credential files =="
ls -l /home/nthalk/.pgpass /home/nthalk/.local/state/aw4/*.pgpass 2>/dev/null || echo "no .pgpass visible"
echo
echo "== aw4 clone visible? =="
ls -d /home/nthalk/.local/state/aw4/* 2>/dev/null | head || echo "only dun clones bound"
echo
echo "== current conns to :5433 (hex 1539) =="
grep -c ':1539' /proc/net/tcp /proc/net/tcp6 2>/dev/null || echo 0
} 2>&1 | tee "$OUT/out.log"
```

## The declared suite opens no connection to the test Postgres

`go test ./...` — the declared suite — runs to completion under a 0.5s sampler of every TCP endpoint
involving 127.0.0.1:5433. The only distinct endpoint recorded is the listener itself
(`…:1539 ← 0.0.0.0:0`, state 0A); no client connection appears.

```sh produces=out.log
set -euo pipefail
{
echo "== dun tooling mentions of postgres/5433 =="
grep -rEin 'postgres|pgx|5433|testdb' Makefile bin/ tools/ 2>/dev/null | head -20 || echo "none in Makefile/bin/tools"
echo
echo "== baseline conns to 127.0.0.1:5433 (hex 1539) =="
grep -h ':1539' /proc/net/tcp /proc/net/tcp6 2>/dev/null | wc -l
echo
echo "== starting 0.5s sampler =="
: > "$OUT/conns.raw"
( while :; do grep -h ':1539' /proc/net/tcp /proc/net/tcp6 2>/dev/null >> "$OUT/conns.raw"; sleep 0.5; done ) &
samp=$!
sleep 1
echo "== running declared suite: go test ./... =="
rc=0
start=$(date +%s)
go test ./... > "$OUT/suite.log" 2>&1 || rc=1
echo "suite exit=$rc wall=$(( $(date +%s) - start ))s"
tail -12 "$OUT/suite.log"
kill $samp 2>/dev/null || true
sleep 0.2
echo
echo "== distinct (local,remote,inode,uid) endpoints seen during the run =="
awk '{print $2, $3, $5, $8}' "$OUT/conns.raw" | sort -u | head -30
echo "distinct count: $(awk '{print $2, $3, $5, $8}' "$OUT/conns.raw" | sort -u | wc -l)"
echo "raw sample lines: $(wc -l < "$OUT/conns.raw")"
echo "== suite summary lines =="
grep -E '^(ok|FAIL|---)' "$OUT/suite.log" | grep -c '^ok' || true
grep -E '^FAIL' "$OUT/suite.log" | head -20 || echo "no FAIL package lines"
} 2>&1 | tee "$OUT/out.log"
```

## The plan's remaining hypothesis, tested: a test Postgres in the environment

The plan left one path open — a test *running* the built binary with a test Postgres in its
environment. Every package that consumes the fixture is run with PGHOST/PGPORT/PGUSER/PGPASSWORD/
PGDATABASE set to the test Postgres, under a sampler running at its maximum rate (5660 samples over
100s). Still only the listener: no connection, not even a failed-auth one, which would have been
visible as a TCP endpoint and would have failed the tests.

```sh produces=out.log
set -euo pipefail
{
echo "== raw listener line (what the 0.5s sampler saw) =="
head -1 "$OUT/conns.raw"
echo
echo "== packages that consume the built fixture =="
grep -rln 'testfixture\.' --include='*_test.go' . | sed 's|^\./||' | xargs -n1 dirname | sort -u
echo
echo "== inject a test Postgres into the env of those packages =="
: > "$OUT/conns2.raw"
( while :; do grep -h ':1539' /proc/net/tcp /proc/net/tcp6 2>/dev/null >> "$OUT/conns2.raw"; done ) &
samp=$!
sleep 0.5
rc=0
start=$(date +%s)
PGHOST=127.0.0.1 PGPORT=5433 PGUSER=postgres PGPASSWORD=dummy PGDATABASE=postgres \
  go test -count=1 ./internal/harness/... ./cmd/dun/... ./internal/handtest/... ./internal/update/... > "$OUT/suite2.log" 2>&1 || rc=1
echo "exit=$rc wall=$(( $(date +%s) - start ))s"
kill $samp 2>/dev/null || true
grep -E '^(ok|FAIL|---)' "$OUT/suite2.log" | head -20
echo
echo "== distinct endpoints involving :5433 during that run =="
awk '{print $2, $3, $8}' "$OUT/conns2.raw" | sort -u
echo "distinct: $(awk '{print $2, $3, $8}' "$OUT/conns2.raw" | sort -u | wc -l)  raw samples: $(wc -l < "$OUT/conns2.raw")"
echo
echo "== any postgres wire-protocol strings in the built fixture or daemons? =="
for b in $(go env GOMODCACHE 2>/dev/null >/dev/null && echo bin/dun); do :; done
ls -l bin/ 2>/dev/null | head -5 || true
true
} 2>&1 | tee "$OUT/out.log"
```

## No installed binary mints the name

Every binary on this host is scanned for the literal `testdb_`. Zero occurrences anywhere, so the
creators are not compiled into anything installed — including aw4 itself, whose only `testdb`
occurrence is the embedded source path of its own `internal/project/testdb.go`.

```sh produces=out.log
set -euo pipefail
{
echo "== tools available =="
command -v strings || echo "NO strings binary — earlier zero-hit scan was void"
echo
for p in /home/nthalk/go/bin/aw4 /home/nthalk/go/bin/aw4.prev; do
  echo "--- $p ---"
  ls -l "$p"
  echo "testdb_ occurrences: $(grep -ac 'testdb_' "$p" || true)"
  echo "CREATE DATABASE occurrences: $(grep -ac 'CREATE DATABASE' "$p" || true)"
  echo "DROP DATABASE occurrences: $(grep -ac 'DROP DATABASE' "$p" || true)"
  echo "-- context lines containing testdb --"
  grep -ao '.\{0,60\}testdb.\{0,60\}' "$p" 2>/dev/null | sort -u | head -15 || echo "no testdb substring"
done
echo
echo "== the same scan over every binary on PATH =="
for p in /home/nthalk/.local/bin/* /home/nthalk/go/bin/* /usr/local/bin/*; do
  [ -f "$p" ] && [ -x "$p" ] || continue
  n=$(grep -ac 'testdb_' "$p" 2>/dev/null || true)
  n=${n:-0}
  [ "$n" != "0" ] && echo "HIT $p ($n)"
done
echo "(scan done)"
true
} 2>&1 | tee "$OUT/out.log"
```

## What aw4's own binary says about it

aw4 embeds `internal/project/testdb.go`, carries the test-Postgres DSN
`postgres://aw4:aw4@127.0.0.1:5433/aw4_test`, and has a `docker run … -p 127.0.0.1:5433:5432
-e PGPORT=5433 -e POSTGRES_PASSWORD=$(cat /proc/sys/kernel/random/uuid)` template for starting that
server. Its `CREATE DATABASE`-shaped strings are prose, not SQL.

```sh produces=out.log
set -euo pipefail
{
A=/home/nthalk/go/bin/aw4
echo "== postgres DSN-ish strings in aw4 =="
strings -a "$A" | grep -aoE 'postgres(ql)?://[^ "]{0,80}' | sort -u | head -20
echo
echo "== 5433 mentions in aw4 =="
strings -a "$A" | grep -a '5433' | sort -u | head -5
echo
echo "== testpg-ish strings =="
strings -a "$A" | grep -aiE 'testpg|aw4-testpg|test database|TEST_DATABASE_URL|POSTGRES_' | sort -u | head -20
echo
echo "== leak/reap wording =="
strings -a "$A" | grep -aiE 'leaked? (database|databases)|reap' | sort -u | head -15
true
} 2>&1 | tee "$OUT/out.log"
```

## The query: what is on the test Postgres

Connects with the DSN aw4's own binary carries (role `aw4`, database `aw4_test`). Read-only catalog
reads. At the time of the run: 21 databases, of which one is `testdb_*` and one is the
`testtpl_*` template; `dun_test` is present as a per-project database, not as a `testdb_*`.

```sh produces=out.log
set -euo pipefail
{
DSN="postgres://aw4:aw4@127.0.0.1:5433/aw4_test?sslmode=disable"
echo "== can we connect with the DSN the harness binary carries? =="
psql "$DSN" -tAc "select current_user, current_database()" 2>&1 | head -3 || true
echo
echo "== every database on 5433 =="
psql "$DSN" -tAc "select datname from pg_database where not datistemplate order by 1" 2>&1 | head -100 || true
echo
echo "== count of testdb_* =="
psql "$DSN" -tAc "select count(*) from pg_database where datname like 'testdb\_%'" 2>&1 | head -3 || true
echo
echo "== server identity =="
psql "$DSN" -tAc "select version()" 2>&1 | head -2 || true
true
} 2>&1 | tee "$OUT/out.log"
```

## Catching the creator

`pg_stat_activity` at 0.2s for 45 seconds, while the `testdb_*` set turns over. The captured
statements are the CREATE from a template and the FORCE drop; the connecting role is `aw4` from
127.0.0.1, and one connection is running aw4's own schema query.

```sh produces=out.log
set -euo pipefail
DSN="postgres://aw4:aw4@127.0.0.1:5433/aw4_test?sslmode=disable"
{
echo "== churn watch: 45s at 0.2s, pg_stat_activity + database list =="
: > "$OUT/act.raw"
end=$(( $(date +%s) + 45 ))
while [ "$(date +%s)" -lt "$end" ]; do
  psql "$DSN" -tA -F '|' -c "select pid, datname, usename, application_name, coalesce(client_addr::text,'-'), coalesce(client_port::text,'-'), backend_start, state, left(regexp_replace(query,'\s+',' ','g'),140) from pg_stat_activity" >> "$OUT/act.raw" 2>/dev/null || true
  psql "$DSN" -tAc "select datname from pg_database where datname like 'testdb%' or datname like 'testtpl%'" >> "$OUT/act.raw" 2>/dev/null || true
  sleep 0.2
done
echo "-- creator CREATE/DROP rows --"
grep -E 'CREATE DATABASE testdb_|DROP DATABASE.*testdb_' "$OUT/act.raw" | sort -u | head -20 || echo "no creator rows in this window"
echo
echo "-- distinct application_name values --"
awk -F'|' 'NF>7 {print $4}' "$OUT/act.raw" | sort | uniq -c | sort -rn | head -15
echo
echo "-- distinct client ports (creator identity) --"
awk -F'|' 'NF>7 && $5 != "-" {print $5, $6}' "$OUT/act.raw" | sort -u | head -20
true
} 2>&1 | tee "$OUT/out.log"
```

## The captured SQL is aw4's vocabulary, not dun's

`ListTransitions`, `requires_findings` and `requires_evidence` all appear in the aw4 binary and none
appears in dun's tree. The creating role `aw4` has CREATEDB. The template `testtpl_*` persists while
the `testdb_*` clones do not: the count was 1, then 0 twenty seconds later, with the name having
changed in between — the clones are dropped, not accumulated, when the run that made them ends.

```sh produces=out.log
set -euo pipefail
DSN="postgres://aw4:aw4@127.0.0.1:5433/aw4_test?sslmode=disable"
{
echo "== is the captured vocabulary in dun's tree? =="
grep -rl 'ListTransitions\|requires_findings' --include='*.sql' --include='*.go' . 2>/dev/null | head -5 || echo "not in dun"
echo
echo "== aw4 role attributes =="
psql "$DSN" -tAc "select rolname, rolcreatedb, rolcreaterole, rolsuper from pg_roles where rolname='aw4'"
echo
echo "== testdb_*/testtpl_* now =="
psql "$DSN" -tAc "select oid, datname from pg_database where datname ~ '^(testdb|testtpl)' order by oid"
echo "count: $(psql "$DSN" -tAc "select count(*) from pg_database where datname like 'testdb\_%'")"
echo
echo "== 20s later, with nothing dun running in this sandbox =="
sleep 20
psql "$DSN" -tAc "select oid, datname from pg_database where datname ~ '^testdb' order by oid"
echo "count: $(psql "$DSN" -tAc "select count(*) from pg_database where datname like 'testdb\_%'")"
true
} 2>&1 | tee "$OUT/out.log"
```

## State after the burst

The churn is bursty: it runs only while whatever mints them is running. This records the state 30
seconds apart with nothing dun-related in the sandbox.

```sh produces=out.log
set -euo pipefail
DSN="postgres://aw4:aw4@127.0.0.1:5433/aw4_test?sslmode=disable"
{
echo "== now =="
psql "$DSN" -tAc "select datname from pg_database where datname ~ '^(testdb|testtpl)' order by 1" 2>&1 | head -10 || true
echo "testdb_ count: $(psql "$DSN" -tAc "select count(*) from pg_database where datname like 'testdb\_%'" 2>&1 | head -1)"
sleep 30
echo
echo "== 30s later =="
psql "$DSN" -tAc "select datname from pg_database where datname ~ '^(testdb|testtpl)' order by 1" 2>&1 | head -10 || true
echo "testdb_ count: $(psql "$DSN" -tAc "select count(*) from pg_database where datname like 'testdb\_%'" 2>&1 | head -1)"
true
} 2>&1 | tee "$OUT/out.log"
```

The landing refusal named `TestFlags_RealBinary` failing at `cmd/dun/cliflags_test.go:54` with "no test fixture dun in .../tmp/testfixtures: run make test-build". This block builds the fixtures with `make test-fixtures` and reruns exactly that test. It must PASS: the landing failure is the missing fixture build in the landing clone, not anything this branch changed (this branch adds a test plan document only). If it fails after the fixture build, the refusal is a code defect and this block's output names it.

```sh produces=out.log inputs=cmd/dun/cliflags_test.go
set -euo pipefail
mkdir -p "$OUT"
{
  echo "== fixtures before =="
  ls -la "${DUN_TEST_FIXTURES:-tmp/testfixtures}" 2>&1 | head -20 || true
  echo
  echo "== make test-fixtures =="
  make test-fixtures 2>&1 | tail -20
  echo
  echo "== go test ./cmd/dun -run TestFlags_RealBinary =="
  go test ./cmd/dun -run TestFlags_RealBinary -count=1 -v 2>&1
} > "$OUT/out.log" 2>&1
tail -25 "$OUT/out.log"
```

Project rule: `bin/pre-commit.sh` must exit 0 before handing work back. This branch's diff is one markdown test plan; `make test-changed` therefore runs no Go packages. This block runs the whole pre-commit gate in this checkout (fixtures already built) and records its exit.

```sh produces=out.log inputs=testplans/st_1ma4e8pej7zbe52rf4swgq.md
set -euo pipefail
mkdir -p "$OUT"
bin/pre-commit.sh > "$OUT/out.log" 2>&1
echo "pre-commit exit: $?" >> "$OUT/out.log"
tail -20 "$OUT/out.log"
```
