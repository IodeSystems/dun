// @vitest-environment happy-dom
// The app shell's own code (shell/): where a page is, the switcher's
// list, and the hand-off of a new system from the apex to its own origin.

import { afterEach, describe, expect, it } from "vitest";
import { ownOrigins, placeOf, systemColour, systemOrigin } from "./origin";
import { forgetKnown, known, labelOf, labelOfID, newSystem, remember, switchTo, takeCreate } from "./systems";

const L = "8d69f274fbd881fa6e81809919718729";
afterEach(() => localStorage.clear());

describe("where a page is", () => {
  it("a system's own origin, an apex, or a plain address", () => {
    expect(placeOf({ hostname: `${L}.dun.example`, host: `${L}.dun.example` })).toEqual({ kind: "system", label: L, apex: "dun.example" });
    expect(placeOf({ hostname: `${L}.localhost`, host: `${L}.localhost:27800` })).toEqual({ kind: "system", label: L, apex: "localhost:27800" });
    expect(placeOf({ hostname: "dun.example", host: "dun.example" })).toEqual({ kind: "apex", apex: "dun.example" });
    expect(placeOf({ hostname: "127.0.0.1", host: "127.0.0.1:7477" })).toEqual({ kind: "plain" });
    expect(placeOf({ hostname: "www.dun.example", host: "www.dun.example" })).toEqual({ kind: "apex", apex: "www.dun.example" });
    expect(systemOrigin(L, "dun.example", "https:")).toBe(`https://${L}.dun.example`);
    expect(systemColour(L)).toMatch(/^hsl\(/);
  });

  it("an apex has origins per system on localhost, else when its wildcard answers", async () => {
    expect(await ownOrigins("localhost:27800", async () => Promise.reject(new Error("never asked")))).toBe(true);
    const asked: string[] = [];
    expect(await ownOrigins("dun.example", async (u) => void asked.push(u))).toBe(true);
    expect(await ownOrigins("dun.example", async () => Promise.reject(new Error("no DNS")))).toBe(false);
    expect(asked[0]).toMatch(/^https?:\/\/check\.dun\.example\/healthz$/);
  });
});

describe("the switcher's list: a name and an address each, nothing else", () => {
  it("remembers, forgets, and only navigates", () => {
    remember("Work", `https://${L}.dun.example/some/path?x=1`);
    expect(known()).toEqual([{ name: "Work", url: `https://${L}.dun.example` }]);
    expect(labelOf(known()[0].url)).toBe(L);
    const went: string[] = [];
    switchTo(known()[0].url, (h) => went.push(h));
    expect(went).toEqual([`https://${L}.dun.example/`]);
    forgetKnown(`https://${L}.dun.example`);
    expect(known()).toEqual([]);
  });

  it("keeps nothing that is not a system's own origin", () => {
    localStorage.setItem("dun.systems", JSON.stringify([{ name: "x", url: "https://evil.example" }, { name: "y", url: `https://${L}.dun.example`, token: "no" }, 7]));
    expect(known()).toEqual([{ name: "y", url: `https://${L}.dun.example` }]);
  });
});

describe("a new system, made at its own origin", () => {
  it("goes with its id in the fragment; the origin takes it only when the id is its own", async () => {
    const n = await newSystem("Work", "dun.example", "https:");
    expect(n.url).toBe(`https://${n.label}.dun.example`);
    const hash = new URL(n.go).hash;
    const got = await takeCreate(n.label, hash);
    expect(got?.name).toBe("Work");
    expect(await labelOfID(got!.id)).toBe(n.label);
    // Another origin's fragment is refused.
    expect(await takeCreate(L, hash)).toBeNull();
    expect(await takeCreate(n.label, "")).toBeNull();
  });
});
