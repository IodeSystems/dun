// Every test file's setup (vite.config.ts setupFiles). vi.waitFor's own
// default deadline is 1 s, wall-clock: on a loaded box a wait for real
// work (WebCrypto, a render) runs past it and fails a test that is only
// slow. Its default here is the test's own deadline (vite.config.ts
// testTimeout, or the test's), less a margin so the wait fails with its
// own message first. A call that names a timeout keeps it.

import { beforeEach, vi } from "vitest";

// Read before any test fakes the clock: waitFor's timers are the real ones.
const realNow = Date.now.bind(Date);
let deadline = 0;

beforeEach((ctx) => {
  const ms = ctx.task.timeout || 120_000;
  deadline = realNow() + ms - Math.min(5_000, ms / 4);
});

const waitFor = vi.waitFor.bind(vi);
vi.waitFor = ((callback: Parameters<typeof vi.waitFor>[0], options?: Parameters<typeof vi.waitFor>[1]) => {
  const o = typeof options === "number" ? { timeout: options } : { ...options };
  o.timeout ??= Math.max(deadline - realNow(), 1_000);
  return waitFor(callback, o);
}) as typeof vi.waitFor;
