// @vitest-environment happy-dom
// A localhost link opens where it lives (preview/local.ts): on this
// machine, the port in a tab at its own origin; elsewhere, the preview.

import { beforeEach, describe, expect, it, vi } from "vitest";

const previews: unknown[] = [];
vi.mock("./open", () => ({ openPreview: (host: string, t: unknown) => previews.push([host, t]) }));
let direct = "none";
let on = false;
vi.mock("../relay/app", () => ({ active: () => on, hostByLabel: (h: string) => (h === "laptop" ? { direct: { state: direct } } : undefined) }));
const { act } = await import("../refs/act");
const { thisMachine, localURL } = await import("./local");

const app = { ok: true, kind: "app", port: 5173, urlPath: "/login?x=1" } as any;
const cand = { kind: "url" } as any;

beforeEach(() => {
  previews.length = 0;
  on = true;
  direct = "none";
});

describe("a localhost link", () => {
  it("opens in a tab at its own origin when its host is this machine", () => {
    const opened = vi.spyOn(window, "open").mockImplementation(() => null);
    direct = "connected"; // the loopback path: this machine, its handshake proves
    expect(thisMachine("laptop")).toBe(true);
    expect(act("laptop", "/w", cand, app)).toBe(true);
    expect(opened).toHaveBeenCalledWith("http://localhost:5173/login?x=1", "_blank", "noopener,noreferrer");
    expect(previews).toEqual([]);
    opened.mockRestore();
  });

  it("is the preview's on another machine, or one only relayed", () => {
    const opened = vi.spyOn(window, "open").mockImplementation(() => null);
    for (const [host, d] of [["laptop", "failed"], ["laptop", "none"], ["box", "connected"]]) {
      direct = d;
      act(host, "/w", cand, app);
    }
    expect(opened).not.toHaveBeenCalled();
    expect(previews.length).toBe(3);
    opened.mockRestore();
  });

  it("puts a path under the port", () => {
    expect(localURL(3000)).toBe("http://localhost:3000/");
    expect(localURL(3000, "api")).toBe("http://localhost:3000/api");
  });
});
