# Test plan: st_1mb8z92xa9gtgpsqtejcas

Run the existing desk instant-open unit tests (device id, open-at-once, queue hold/edit/reload, failed start, adding a context) at current base.

```sh inputs=desk/src/instant.test.tsx
set -o pipefail; TZ=UTC npx vitest run --root desk desk/src/instant.test.tsx 2>&1 | tail -40
```
