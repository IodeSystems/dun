import { describe, expect, it } from "vitest";
import { fromForm, kindOf, MASK, masked, resolvedLine, saveRoute, summary, toForm, upsert, type ServerEntry } from "./mcp";

describe("the server form", () => {
  it("round-trips a command server, its masked secret kept masked", () => {
    const e: ServerEntry = { id: "gh", command: "gh-mcp", args: ["--stdio"], env: [`TOKEN=${MASK}`, "REF=$HOME"], via: "inline", on: true };
    const f = toForm(e);
    expect(f.kind).toBe("command");
    expect(f.env).toBe(`TOKEN=${MASK}\nREF=$HOME`);
    expect(masked(f.env)).toBe(true);
    expect(fromForm(f)).toEqual(e);
  });
  it("makes a url server with headers and a bearer", () => {
    const f = { ...toForm(), id: "remote", kind: "url" as const, url: "https://x.example/mcp", headers: "X-Key: k\n", bearer: "b" };
    expect(fromForm(f)).toEqual({ id: "remote", url: "https://x.example/mcp", headers: { "X-Key": "k" }, bearer: "b", via: "mcpx", on: true });
  });
  it("makes a reference: an id and a switch", () => {
    const f = { ...toForm({ id: "github", on: false }) };
    expect(f.kind).toBe("reference");
    expect(fromForm(f)).toEqual({ id: "github", via: "mcpx", on: false });
    expect(fromForm({ ...f, on: "unset" })).toEqual({ id: "github", via: "mcpx" });
  });
  it("refuses what the gateway would", () => {
    expect(fromForm({ ...toForm(), id: "office:github", command: "x" })).toMatch(/id/);
    expect(fromForm({ ...toForm(), id: "a" })).toMatch(/command/);
    expect(fromForm({ ...toForm(), id: "a", kind: "url", url: "ftp://x" })).toMatch(/url/);
    expect(fromForm({ ...toForm(), id: "a", command: "x", env: "NOEQUALS" })).toMatch(/KEY=value/);
  });
});

describe("the list", () => {
  it("says what runs a server, no secret", () => {
    expect(summary({ id: "a", command: "npx", args: ["-y", "srv"], env: ["T=secret"] })).toBe("npx -y srv");
    expect(summary({ id: "a", image: "ghcr.io/x/y:1" })).toBe("podman: ghcr.io/x/y:1");
    expect(kindOf({ id: "a" })).toBe("reference");
    expect(summary({ id: "a" })).toBe("dun's server of this id");
    expect(summary({ id: "a", on: false }, "host box")).toBe("as defined at host box");
  });
  it("replaces in place, renames, or appends", () => {
    const l = [{ id: "a" }, { id: "b" }, { id: "c" }];
    expect(upsert(l, "b", { id: "b", command: "x" }).map((e) => e.id + (e.command ?? ""))).toEqual(["a", "bx", "c"]);
    expect(upsert(l, null, { id: "d" }).map((e) => e.id)).toEqual(["a", "b", "c", "d"]);
    expect(upsert(l, null, { id: "a", command: "y" }).map((e) => e.id)).toEqual(["b", "c", "a"]);
  });
  it("routes a save by scope", () => {
    const t = { host: "h", agent: "claude", sessionId: "s 1" };
    expect(saveRoute("global", t)).toBe("mcp/global");
    expect(saveRoute("project", t, "/home/x/p q")).toBe("mcp/project?path=%2Fhome%2Fx%2Fp%20q");
    expect(saveRoute("session", t)).toBe("mcp/session?agent=claude&session=s+1");
  });
  it("explains a resolved server", () => {
    expect(resolvedLine({ id: "e", isOn: true, inline: false, defScope: "global", onScope: "", viaScope: "" })).toBe("on (global) · mcpx (default) · defined at global");
    expect(resolvedLine({ id: "g", isOn: false, inline: true, defScope: "", onScope: "session", viaScope: "project" })).toBe("off (session) · inline (project) · dun's own server");
  });
});
