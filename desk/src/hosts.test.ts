import { describe, expect, it } from "vitest";
import { agentURL } from "./acp";
import { connKey, fileKey, folderName, filesHostOf, hostPath, matchHost, migrateWins, modelSetupAction, sessionKey, sessionName, winSessionKey, winTitle, wsURL, type AgentInfo } from "./hosts";
import { newSession } from "./session";

describe("host addressing", () => {
  it("puts every host-scoped route under /h/<host>/", () => {
    expect(hostPath("box", "agents")).toBe("/h/box/agents");
    expect(hostPath("box", "/fs/list?path=%2Fw")).toBe("/h/box/fs/list?path=%2Fw");
    expect(agentURL("box", "dun", "https://desk.example/x")).toBe("wss://desk.example/h/box/a/dun/acp");
    expect(agentURL("my.host", "claude-code", "http://127.0.0.1:7477/")).toBe("ws://127.0.0.1:7477/h/my.host/a/claude-code/acp");
    expect(wsURL(hostPath("box", "fs/ws"), "http://127.0.0.1:7477/")).toBe("ws://127.0.0.1:7477/h/box/fs/ws");
  });

  it("keys sessions, connections and files by host", () => {
    // The fake agent on two hosts both call their first session s1.
    expect(sessionKey("a", "fake", "s1")).not.toBe(sessionKey("b", "fake", "s1"));
    expect(connKey("a", "fake")).not.toBe(connKey("b", "fake"));
    expect(fileKey("a", "/w/x")).not.toBe(fileKey("b", "/w/x"));
    const s = newSession("s1", "fake", "/w", "b");
    expect(s.key).toBe(sessionKey("b", "fake", "s1"));
    expect(s.host).toBe("b");
    expect(winSessionKey({ id: "w1", kind: "session", host: "b", workspace: "b", agent: "fake", sessionId: "s1", cwd: "/w" })).toBe(s.key);
  });

  it("filters by host for @host", () => {
    expect(matchHost("bo", "box")).toBe(true);
    expect(matchHost("BOX", "box")).toBe(true);
    expect(matchHost("desk", "box")).toBe(false);
    expect(matchHost("", "box")).toBe(true);
  });
});

describe("a saved desk", () => {
  it("puts windows saved before hosts on this gateway's host", () => {
    const saved = {
      hosts: { id: "hosts", kind: "hosts" },
      w1: { id: "w1", kind: "session", agent: "dun", sessionId: "s1", cwd: "/w" },
      w2: { id: "w2", kind: "session", host: "box", agent: "dun", sessionId: "s1", cwd: "/w" },
      e1: { id: "e1", kind: "editor", host: "box", path: "/w/a.go" },
      e2: { id: "e2", kind: "editor", path: "/w/b.go" },
      f1: { id: "f1", kind: "files", host: "", root: "/w", path: "/w" },
    };
    const wins = migrateWins(saved, "desk");
    expect(wins.hosts).toEqual({ id: "hosts", kind: "host", host: "desk" }); // the stacked window, gone: this host's

    expect(filesHostOf(wins.w1)).toBe("desk");
    expect(filesHostOf(wins.w2)).toBe("box");
    expect(filesHostOf(wins.e1)).toBe("box");
    expect(filesHostOf(wins.e2)).toBe("desk");
    expect(filesHostOf(wins.f1)).toBe("desk");
    expect(filesHostOf(wins.hosts)).toBe("desk");
    expect((wins.w1 as any).sessionId).toBe("s1");
    // A session saved without a workspace has its files where its agent is.
    expect((wins.w2 as any).workspace).toBe("box");
    expect((wins.w1 as any).workspace).toBe("desk");
  });

  it("opens a saved sub-agent window (the engine's child N, before 6f) as its own session's, \"<owner>.<N>\"", () => {
    const w = migrateWins({ a: { id: "a", kind: "agent", host: "box", agent: "dun", sessionId: "s1", cwd: "/w", child: 2 } }, "desk").a;
    expect(w).toEqual({ id: "a", kind: "session", host: "box", workspace: "box", agent: "dun", sessionId: "s1.2", cwd: "/w" });
  });

  it("finds a session's files on its workspace host, not its agent's", () => {
    const moved = { id: "w", kind: "session" as const, host: "gpu", workspace: "laptop", agent: "dun", sessionId: "s", cwd: "/w" };
    expect(filesHostOf(moved)).toBe("laptop");
    expect(migrateWins({ w: moved }, "desk").w).toEqual(moved);
    expect(winSessionKey(moved)).toBe(sessionKey("gpu", "dun", "s")); // its ACP connection is the agent host's
  });

  it("opens a Plans window kept on its list or Tasks, both gone (docs/notes/desk-asks.md phase h), on the queue; the rest as kept", () => {
    const kept = (view: unknown) => migrateWins({ plans: { id: "plans", kind: "plans", view } }, "desk").plans as any;
    for (const v of ["asks", "proposals", "tasks", 7, null]) expect(kept(v).view).toEqual({ queue: "" });
    for (const v of [{ queue: "hz\na" }, { queue: "", of: "hz/dun/d1" }, { host: "hz", session: "d1" }, { host: "hz", ask: "a" }, { yours: "open" }, { host: "hz", yourAsk: "y" }]) expect(kept(v).view).toEqual(v);
    expect(winTitle(kept("tasks"), "desk")).toBe("Waiting on you");
  });

  it("drops what is not a window", () => {
    expect(migrateWins({ x: null, y: 3 } as any, "desk")).toEqual({});
    expect(migrateWins(undefined as any, "desk")).toEqual({});
  });
});

describe("the setup-model action for an unconfigured dun agent", () => {
  const agent = (dun?: AgentInfo["dun"]): AgentInfo => ({ name: "dun", running: false, dun });

  it("is offered for a dun agent whose host has no model", () => {
    const status = { configured: false, setup: true };
    expect(modelSetupAction(agent(status))).toEqual(status);
  });

  it("is not offered for a dun agent that is configured", () => {
    expect(modelSetupAction(agent({ configured: true, setup: false, provider: "api.example.com", model: "m", keySet: true }))).toBe(null);
  });

  it("is not offered for an agent that is not dun's", () => {
    expect(modelSetupAction({ name: "claude-code", running: true })).toBe(null);
  });

  it("is not offered on a contradictory row (setup set, a model configured)", () => {
    expect(modelSetupAction(agent({ configured: true, setup: true }))).toBe(null);
  });

  it("submits host-routed, so a relay-only host works", () => {
    expect(hostPath("box", "setup-model")).toBe("/h/box/setup-model");
  });
});

describe("titles", () => {
  it("name a session by its name: its title, else its folder's", () => {
    const w = { id: "w", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s", cwd: "/home/me/src/dun/" } as const;
    expect(winTitle(w, "desk")).toBe("dun");
    expect(winTitle(w, "desk", { "box/fake/s": { title: "  Fix the build " } })).toBe("Fix the build");
    expect(winTitle(w, "desk", { "box/fake/s": { title: "  " } })).toBe("dun");
    expect(winTitle({ ...w, cwd: "/" }, "desk")).toBe("/");
  });
  it("name the folder: its path's last element", () => {
    expect(folderName("/home/me/src/iodesystems/dun")).toBe("dun");
    expect(folderName("~/notes/")).toBe("notes");
    expect(folderName("/")).toBe("/");
    expect(folderName("")).toBe("");
    expect(sessionName({ cwd: "" })).toBe("session");
    expect(sessionName({ title: "Hint bar", cwd: "/w/dun" })).toBe("Hint bar");
  });
  it("name the host", () => {
    expect(winTitle({ id: "e", kind: "editor", host: "box", path: "/w/a.go" }, "desk")).toBe("a.go @ box");
    expect(winTitle({ id: "e", kind: "editor", host: "desk", path: "/w/a.go" }, "desk")).toBe("a.go");
    expect(winTitle({ id: "f", kind: "files", host: "box", root: "/w", path: "/w/sub" }, "desk")).toBe("Files: sub @ box");
  });
});
