# Test plan: st_1ma5njtrmez59hdvj9enmb

Desk debug tests: BugDialog screenshot composition (part drag, whole window, unchecked) and capture region mapping.

```sh inputs=desk/src/debug/BugDialog.tsx,desk/src/debug/capture.ts,desk/src/debug/bugdialog.test.tsx,desk/src/debug/capture.test.ts,desk/src/debug/debug.css
cd desk && (command -v pnpm || ls node_modules/.bin/vitest 2>/dev/null || echo "no pnpm/node_modules") && (pnpm vitest run src/debug/bugdialog.test.tsx src/debug/capture.test.ts 2>&1 | tee /tmp/dbg-test.log; test ${PIPESTATUS[0]} -eq 0)
```

Install desk deps then run BugDialog screenshot composition and capture region tests.

```sh inputs=src/debug/bugdialog.test.tsx,src/debug/capture.test.ts
cd desk && pnpm install --frozen-lockfile --ignore-scripts 2>&1 | tail -5; pnpm vitest run src/debug/bugdialog.test.tsx src/debug/capture.test.ts
```

Typecheck the desk with the new capture module and BugDialog changes.

```sh inputs=src/debug/bugdialog.test.tsx,src/debug/capture.test.ts
cd desk && pnpm exec tsc -b
```

The unrelated queue timeout from pre-commit, run alone.

```sh inputs=src/plans/queue.test.tsx
cd desk && pnpm vitest run src/plans/queue.test.tsx
```
