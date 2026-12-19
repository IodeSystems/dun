// New host's steps (tiles/newhost.ts): where each stands as the pairing and
// the host report, and what the window says for each failure.

import { describe, expect, it } from "vitest";
import { execFileSync } from "node:child_process";
import type { HostInfo } from "../hosts";
import { failWords, hostNameOK, moveLine, newHostSteps, pairLine, type Pairing } from "./newhost";

const NOW = 1_000_000;
const at = (pairing: Pairing, host?: Partial<HostInfo>, hasSession = false) =>
  Object.fromEntries(newHostSteps({ pairing, now: NOW, host: host ? ({ name: "pi5", reachable: true, agents: [], ...host } as HostInfo) : undefined, hasSession }).map((s) => [s.id, [s.state, s.detail]]));
const joined: Pairing = { phase: "joined", name: "pi5" };
const dun = (dunState: { configured: boolean; setup: boolean; model?: string }) => ({ agents: [{ name: "dun.managed", running: false, kind: "dun", label: "dun v0.24.3 · managed", default: true, dun: dunState }] });

describe("New host's steps", () => {
  it("waits for the machine with the code's time left, then marks the code spent when it runs out", () => {
    expect(at({ phase: "asking" }).run).toEqual(["now", "Asking the relay for a code…"]);
    expect(at({ phase: "waiting", code: "7-a-b-c", expires: NOW + 95_000 }).run).toEqual(["now", "The code works once. Waiting for the machine… (1:35 left)"]);
    expect(at({ phase: "waiting", code: "7-a-b-c", expires: NOW - 1 }).run[0]).toBe("bad");
  });

  it("says each pairing failure where it happened", () => {
    expect(at({ phase: "failed", why: "relay", error: failWords("relay", "offline") }).run).toEqual(["bad", "The relay: offline. Check the connection, then get a new code."]);
    expect(at({ phase: "failed", why: "wrongCode", error: failWords("wrongCode") }).run[1]).toContain("someone is guessing");
    const a = at({ phase: "failed", why: "approval", error: failWords("approval", "desktop: the code is not valid"), name: "pi5" });
    expect(a.run[0]).toBe("ok");
    expect(a.approve[0]).toBe("bad");
    expect(a.approve[1]).toContain("This pairing is spent");
    expect(at({ phase: "arrived", name: "pi5", error: "That code is not right." }).approve).toEqual(["bad", "That code is not right."]);
  });

  it("follows the host once it joined: not answering yet, no dun, an install, one that failed, one it cannot do", () => {
    expect(at(joined).dun[1]).toBe("Waiting for pi5 to answer through the system…");
    expect(at(joined, { reachable: false }).dun[0]).toBe("now");
    expect(at(joined, { agentSetup: { install: ["dun"] } }).dun).toEqual(["now", "No dun on pi5. Install it: dun-acp fetches dun's signed release and checks it there."]);
    expect(at(joined, { install: { state: "running" } }).dun).toEqual(["now", "Installing dun…"]);
    expect(at(joined, { agentSetup: { install: ["dun"] }, install: { state: "failed", error: "sha256 mismatch" } }).dun).toEqual(["bad", "The install failed: sha256 mismatch. Try again, or install dun on pi5 by hand."]);
    expect(at(joined, {}).dun[0]).toBe("bad"); // no dun, and its dun-acp cannot install one
    expect(at(joined, { agentSetup: { install: ["dun"] } }).model[0]).toBe("todo");
  });

  it("asks for a model before anything else works, then the first session", () => {
    const none = at(joined, dun({ configured: false, setup: true }));
    expect(none.dun[0]).toBe("ok");
    expect(none.model[0]).toBe("now");
    expect(none.model[1]).toContain("nothing here works until it has one");
    expect(none.session[0]).toBe("todo");
    const set = at(joined, dun({ configured: true, setup: false, model: "m1" }));
    expect(set.model[0]).toBe("ok");
    expect(set.session[0]).toBe("now");
    expect(at(joined, dun({ configured: true, setup: false }), true).session[0]).toBe("ok");
  });

  it("takes a name the desk can address", () => {
    expect(hostNameOK("pi5")).toBe(true);
    expect(hostNameOK("my pi")).toBe(false);
    expect(hostNameOK("")).toBe(false);
  });
});

describe("New host as a separate user", () => {
  const steps = (i: Partial<Parameters<typeof newHostSteps>[0]>) => Object.fromEntries(newHostSteps({ pairing: joined, now: NOW, hasSession: false, host: { name: "pi5", reachable: true, agents: [] } as HostInfo, ...i }).map((s) => [s.id, s]));
  it("puts trust first: the line asks for root once, with --user", () => {
    expect(newHostSteps({ pairing: { phase: "waiting", code: "7-a", expires: NOW + 1000 }, now: NOW, hasSession: false, separate: true })[0].title).toBe("Run this on the new machine: it asks for root once");
    expect(pairLine("https://app.example", "7-a", "dun")).toBe("curl -fsSL https://app.example/install.sh | sh -s -- --pair 7-a --relay https://app.example --user dun");
    expect(pairLine("https://app.example", "7-a")).not.toContain("--user");
  });
  it("moves the folder the shell expands: the person's DUN_ACP_HOME, else the default", () => {
    const line = moveLine("https://app.example");
    // The desk cannot see the machine's environment, so the line names the
    // folder as the shell expands it, and what the shell makes of it is
    // what install.sh --move-home is handed (internal/acpgw/config.go).
    const folder = line.slice(line.lastIndexOf("--move-home ") + "--move-home ".length);
    expect(folder).toBe("${DUN_ACP_HOME:-$HOME/.config/dun-acp}");
    const expanded = (env: Record<string, string>) => execFileSync("/bin/sh", ["-c", `printf %s "${folder}"`], { env }).toString();
    expect(expanded({ HOME: "/home/c", DUN_ACP_HOME: "/home/c/acp-beta" })).toBe("/home/c/acp-beta");
    expect(expanded({ HOME: "/home/c" })).toBe("/home/c/.config/dun-acp");
  });
  it("then its folders: grant one, and the step ticks; your own user is labelled less isolated", () => {
    expect(newHostSteps({ pairing: joined, now: NOW, hasSession: false }).map((s) => s.id)).toEqual(["run", "approve", "folders", "dun", "model", "session"]);
    expect(steps({ separate: true }).folders.state).toBe("now"); // asking which user
    expect(steps({ separate: true, iso: { user: "dun", separate: true, folders: 0 } }).folders).toMatchObject({ state: "now", title: "Runs as dun" });
    expect(steps({ separate: true, iso: { user: "dun", separate: true, folders: 2 } }).folders).toMatchObject({ state: "ok", title: "Runs as dun: 2 folders" });
    expect(steps({ iso: { user: "c", separate: false, folders: 0 } }).folders).toMatchObject({ state: "ok", title: "Runs as c, your own user", detail: expect.stringContaining("Less isolated") });
  });
});
