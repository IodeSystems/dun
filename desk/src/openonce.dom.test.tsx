// @vitest-environment happy-dom
// The pulse drawn (docs/ux-desk.md "One window per thing"): a session
// opened again while its window is open puts .flashWin on its tile (the
// phone: its screen) for FLASH_MS, then takes it off.

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as store from "./store";
import { cleanup, drawn, seed } from "./testdesk";

globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

afterEach(() => {
  vi.useRealTimers();
  cleanup();
});

describe("a window opened again", () => {
  for (const phone of [false, true])
    it(`pulses once (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      const el = await drawn();
      const sel = phone ? ".pBody.flashWin" : ".tile.flashWin";
      expect(el.querySelector(sel)).toBeNull();
      vi.useFakeTimers();
      const key = Object.keys(store.get().sessions)[0];
      act(() => store.reopenSession(key));
      expect(Object.values(store.get().wins).filter((w) => w.kind === "session").length).toBe(1);
      expect(el.querySelector(sel)).not.toBeNull();
      act(() => vi.advanceTimersByTime(store.FLASH_MS));
      expect(el.querySelector(sel)).toBeNull();
    });
});
