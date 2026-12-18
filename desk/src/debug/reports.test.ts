import { describe, expect, it } from "vitest";
import { createReporter, errorKey, MAX_PER_PAGE, signedBytes, topFrame, type ErrorBody } from "./reports";
import { filedWords } from "./BugDialog";

function reporter(enabled = true) {
  const sent: ErrorBody[] = [];
  const r = createReporter({ send: async (b) => void sent.push(b), enabled: () => enabled, context: () => "ctx", build: () => "index-x", route: () => "/" });
  return { r, sent };
}

describe("error logs", () => {
  it("sends each distinct error once a page load", () => {
    const { r, sent } = reporter();
    const e = new Error("boom");
    e.stack = "Error: boom\n    at f (https://app.example/assets/index-1.js:10:5)";
    r.report(e, "error");
    const again = new Error("boom");
    again.stack = "Error: boom\n    at f (https://app.example/assets/index-1.js:99:1)"; // same frame, another line
    r.report(again, "error");
    r.report(new Error("another"), "unhandledrejection");
    expect(sent.map((s) => s.message)).toEqual(["boom", "another"]);
    expect(sent[0]).toMatchObject({ where: "error", build: "index-x", context: "ctx" });
  });
  it("sends at most MAX_PER_PAGE, then nothing", () => {
    const { r, sent } = reporter();
    for (let i = 0; i < 50; i++) r.report(new Error(`loop ${i}`), "error");
    expect(sent.length).toBe(MAX_PER_PAGE);
  });
  it("sends nothing while turned off, and redacts what it sends", () => {
    const off = reporter(false);
    off.r.report(new Error("x"), "error");
    expect(off.sent).toEqual([]);
    const on = reporter();
    on.r.report(new Error("fetch /preview/c/Zx81kQp0aL3mN7vB2cD9eF4g/ failed: Bearer abcDEF1234567890xyz"), "error");
    expect(on.sent[0].message).not.toContain("Zx81kQp0aL3mN7vB2cD9eF4g");
    expect(on.sent[0].message).not.toContain("abcDEF1234567890xyz");
  });
  it("does not send a ResizeObserver loop notification: it is no crash", () => {
    const { r, sent } = reporter();
    // window's error event carries it as a message, with no Error.
    r.report("ResizeObserver loop completed with undelivered notifications.", "error");
    r.report("ResizeObserver loop limit exceeded", "error");
    r.report(new Error("ResizeObserver is not defined"), "error");
    expect(sent.map((s) => s.message)).toEqual(["ResizeObserver is not defined"]);
  });
  it("keys an error on its message and top frame, as aw4 does", () => {
    expect(topFrame("Error: x\n    at f (a.js:1:2)\n    at g (b.js:3:4)")).toBe("at f (a.js)");
    expect(topFrame("f@https://x/a.js:1:2")).toBe("f@https://x/a.js");
    expect(errorKey(" x ", "")).toBe("x\n");
  });
});

describe("signed reports", () => {
  it("signs the bytes the server checks (internal/bugreport TestSignedBytesVector)", async () => {
    const b = await signedBytes("sys1", new Uint8Array(32).fill(1), 1700000000000, new Uint8Array(16).fill(2), '{"text":"x"}');
    const h = new Uint8Array(await crypto.subtle.digest("SHA-256", b as BufferSource));
    expect([...h].map((x) => x.toString(16).padStart(2, "0")).join("")).toBe("7da6014a1dd9b78b53a03dac17612e0d0896d552f65d78d3da3fab21aed1fbbe");
  });
  it("says a report waits for review when the tracker says so", () => {
    expect(filedWords({ issue: "AW-7" })).toBe("Reported as AW-7.");
    expect(filedWords({ issue: "AW-7", status: "awaiting_approval" })).toBe("Reported as AW-7; waiting for review.");
  });
});
