// @vitest-environment happy-dom
// Prove isolation's browser half (isolation.ts): this origin's storage
// searched for another system's strings, as they are, in base64 and in
// hex; the switcher's list may name other systems' addresses and nothing
// else.

import { afterEach, describe, expect, it } from "vitest";
import { b64, hex, utf8 } from "./bytes";
import { forms, scanOrigin } from "./isolation";

afterEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

const CANARY = "dun-canary-0123456789abcdef0123456789abcdef";
const LABEL = "8d69f274fbd881fa6e81809919718729";

describe("the origin's storage, searched", () => {
  it("finds a canary as it is, in base64 and in hex, in either storage", async () => {
    expect(await scanOrigin([CANARY])).toEqual([]);
    localStorage.setItem("a", JSON.stringify({ x: CANARY }));
    sessionStorage.setItem("b", b64(utf8(CANARY)));
    localStorage.setItem("c", hex(utf8(CANARY)));
    expect((await scanOrigin([CANARY])).map((f) => f.where).sort()).toEqual(["localStorage[a]", "localStorage[c]", "sessionStorage[b]"]);
    // A key is searched too.
    localStorage.clear();
    sessionStorage.clear();
    localStorage.setItem("x." + CANARY, "1");
    expect(await scanOrigin([CANARY])).toEqual([{ needle: CANARY, where: `localStorage[x.${CANARY}]` }]);
  });

  it("finds another system's label, its hex as base64 too, but not in the switcher's list it is allowed in", async () => {
    const bytes = Uint8Array.from(LABEL.match(/../g)!.map((x) => parseInt(x, 16)));
    expect(forms(LABEL)).toContain(b64(bytes).replace(/=+$/, ""));
    localStorage.setItem("dun.systems", JSON.stringify([{ name: "Work", url: `https://${LABEL}.example.com` }]));
    const allow = [{ where: "localStorage[dun.systems]", needles: [LABEL] }];
    expect(await scanOrigin([LABEL], allow)).toEqual([]);
    // A canary there is still found: the list carries addresses only.
    localStorage.setItem("dun.systems", JSON.stringify([{ name: CANARY, url: `https://${LABEL}.example.com` }]));
    expect(await scanOrigin([LABEL, CANARY], allow)).toEqual([{ needle: CANARY, where: "localStorage[dun.systems]" }]);
    localStorage.setItem("desk", b64(bytes));
    expect(await scanOrigin([LABEL], allow)).toEqual([{ needle: LABEL, where: "localStorage[desk]" }]);
  });
});
