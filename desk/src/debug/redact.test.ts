import { describe, expect, it } from "vitest";
import { looksSecret, R, redactText, redactURL, redactValue } from "./redact";
import { Recorder } from "./recorder";
import { buildReport } from "./report";

const base = "https://app.dun.example/";
const TOKEN = "dGhpc0lzQVNlY3JldFRva2VuMTIzNDU2Nzg5MA";
const CAP = "Zx81kQp0aL3mN7vB2cD9eF4g";
const NONCE = "a1b2c3d4e5f60718293a4b5c6d7e8f90";
const INVITE = "acorn-bagel-cactus-delta-eagle-falcon";

describe("redactURL", () => {
  it("keeps the path's shape, not query values or the fragment", () => {
    expect(redactURL("/h/carbon/fs/list?path=/home/carl/secret&depth=2#frag", base)).toBe(`/h/carbon/fs/list?path=${R}&depth=${R}`);
  });
  it("replaces a preview's capability, on a host or not", () => {
    expect(redactURL(`/preview/c/${CAP}/index.html`, base)).toBe(`/preview/c/${R}/index.html`);
    expect(redactURL(`/h/carbon/preview/c/${CAP}/a/b.js`, base)).toBe(`/h/carbon/preview/c/${R}/a/b.js`);
    expect(redactURL("/preview/open", base)).toBe("/preview/open");
  });
  it("replaces a loopback nonce, a relay mailbox, and any token-shaped segment", () => {
    expect(redactURL(`ws://127.0.0.1:7999/tunnel/${NONCE}`, base)).toBe(`ws://127.0.0.1:7999/tunnel/${R}`);
    expect(redactURL(`wss://app.dun.example/relay/dev/mbx42`, base)).toBe(`wss://app.dun.example/relay/dev/${R}`);
    expect(redactURL(`/h/carbon/a/${TOKEN}/acp`, base)).toBe(`/h/carbon/a/${R}/acp`);
  });
  it("drops a URL's user and password", () => {
    expect(redactURL("https://carl:hunter2@example.org/x", base)).toBe("https://example.org/x");
  });
  it("leaves ordinary names alone", () => {
    expect(redactURL("/h/carbon/a/dun/acp", base)).toBe("/h/carbon/a/dun/acp");
    expect(looksSecret("session-tile-123")).toBe(false);
  });
});

describe("redactText", () => {
  it("takes out credentials named as such", () => {
    const s = redactText(`Authorization: Bearer ${TOKEN}; cookie: dun_acp_token=${TOKEN}; token=${TOKEN} "apiKey": "${TOKEN}"`);
    expect(s).not.toContain(TOKEN);
  });
  it("takes out URLs' secrets inside text", () => {
    const s = redactText(`fetch failed: https://app.dun.example/preview/c/${CAP}/x.html?k=v and /h/carbon/preview/c/${CAP}/`);
    expect(s).not.toContain(CAP);
    expect(s).toContain("/preview/c/");
  });
  it("takes out an invite or pairing code", () => {
    expect(redactText(`redeem ${INVITE} failed`)).not.toContain("cactus-delta");
    expect(redactText("redeem acorn bagel cactus delta failed")).toBe(`redeem ${R} failed`);
  });
  it("caps its length", () => {
    expect(redactText("x".repeat(5000), 100).length).toBeLessThanOrEqual(101);
  });
});

describe("a report", () => {
  it("never carries a token, cookie, capability, nonce or invite, wherever they came in", () => {
    const r = new Recorder();
    r.request({ via: "http", method: "GET", url: `/h/carbon/preview/c/${CAP}/index.html?token=${TOKEN}`, status: 200, ms: 3, bytes: 10 });
    r.request({ via: "tunnel", method: "POST", url: `/login?invite=${INVITE}`, status: 0, ms: 3, bytes: null, error: `Bearer ${TOKEN}` });
    r.sockOpen("direct", `ws://127.0.0.1:7999/tunnel/${NONCE}`);
    r.sockClose("relay", `wss://app.dun.example/relay/dev/${NONCE}`, 4403, `invite ${INVITE} refused`);
    r.retry(`tunnel wss://app.dun.example/relay/dev/${NONCE}`, 500, `cookie: dun_acp_token=${TOKEN}`);
    r.error("error", `boom at /preview/c/${CAP}/`, `Error: x\n    at f (https://app.dun.example/h/x/preview/c/${CAP}/a.js:1:2)`);
    r.error("console.error", `Set-Cookie: dun_acp_token=${TOKEN}`);
    r.tunnel("carbon", { state: "connecting", path: "relay", why: `token=${TOKEN}`, direct: "failed", handshakeMs: {} });
    const json = JSON.stringify(buildReport(r));
    for (const s of [TOKEN, CAP, NONCE, "cactus-delta", "hunter2"]) expect(json).not.toContain(s);
    expect(json).toContain("/preview/c/"); // the shape stays
  });
  it("redactValue drops fields named for secrets", () => {
    expect(redactValue({ token: "abc", nested: { cookie: "x", ok: "fine" } })).toEqual({ token: R, nested: { cookie: R, ok: "fine" } });
  });
});
