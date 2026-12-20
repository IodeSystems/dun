# Test plan: st_1ma5p3475cznkex3bname6

Rail model: pipsOf over a state with an ask in flight, a running job, a finished verdict and a log returns exactly those four pips (grip last in railStack); over a state with none it returns the empty list (grip alone).

```sh inputs=desk/src/phone/rail.ts,desk/src/phone/rail.test.ts
set -e
test -f desk/src/phone/rail.ts
test -f desk/src/phone/rail.test.ts
test -d desk/node_modules || (cd desk && npm ci --no-audit --no-fund)
npx --prefix desk vitest run --root . --config desk/vite.config.ts desk/src/phone/rail.test.ts
```

Desk typecheck over the new rail module and its test.

```sh inputs=desk/src/phone/rail.ts,desk/src/phone/rail.test.ts
cd desk && npx tsc -b --pretty false
```

Re-run the single pre-commit failure in isolation: the phone bar over Waiting on you (queue.test.tsx) — a timeout importing ../phone/Phone, which this diff does not touch.

```sh inputs=desk/src/plans/queue.test.tsx,desk/src/phone/Phone.tsx
npx --prefix desk vitest run --root . --config desk/vite.config.ts desk/src/plans/queue.test.tsx -t "says how many wait"
```

Answered-vs-asks precedence: an ask present in both `asks` and `answered` (same host/id, as `plansNow()` holds it between `markAnswered` and the next host read) returns exactly one verdict pip, not an ask plus a verdict; the existing rail cases still pass.

```sh inputs=desk/src/phone/rail.ts,desk/src/phone/rail.test.ts
set -e
test -d desk/node_modules || (cd desk && npm ci --no-audit --no-fund)
npx --prefix desk vitest run --root . --config desk/vite.config.ts desk/src/phone/rail.test.ts
```
