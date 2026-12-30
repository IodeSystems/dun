// @vitest-environment happy-dom
// A session closed while its load waits on its host, opened again: shown
// again at once, not left out until the first load ends (store.ts load).

import { afterEach, expect, it } from "vitest";
import * as store from "./store";
import * as wm from "./wm";

afterEach(() => store.setConnForTest("hz", "dun", null));

it("a session closed while its host is not open, opened again, is shown again", () => {
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, mru: [], layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  store.setConnForTest("hz", "dun", { state: "connecting", request: async () => ({}) } as any); // never open: the first load waits
  const key = store.attachSession("hz", "dun", "d1", "/w");
  expect(store.get().sessions[key]?.connected).toBe(false);
  store.set((st) => {
    const { [key]: _, ...rest } = st.sessions;
    return { sessions: rest };
  });
  store.resumeSession("hz", "dun", "d1", "/w");
  expect(store.get().sessions[key]?.connected).toBe(false); // shown, as disconnected, until its host answers
  expect(Object.values(store.get().wins).some((w) => w.kind === "session" && w.sessionId === "d1")).toBe(true);
});
