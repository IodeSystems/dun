import { describe, expect, it } from "vitest";
import { IDLE_LOOP, RECONNECT_LOOP, Recorder, Ring, ROOT } from "./recorder";

/** A recorder on a clock the test moves. */
function clocked() {
  const r = new Recorder();
  const c = { t: 1_000_000 };
  r.now = () => c.t;
  return { r, c };
}

describe("the ring buffer", () => {
  it("keeps the newest max, oldest first, and counts what it dropped", () => {
    const g = new Ring<number>(3);
    for (let i = 1; i <= 7; i++) g.push(i);
    expect(g.items()).toEqual([5, 6, 7]);
    expect(g.length).toBe(3);
    expect(g.dropped).toBe(4);
    expect(g.last()).toBe(7);
  });
  it("bounds every list the recorder keeps", () => {
    const { r } = clocked();
    for (let i = 0; i < 2000; i++) {
      r.request({ via: "http", method: "GET", url: `/x/${i}`, status: 200, ms: 1, bytes: 1 });
      r.error("console.warn", `warning ${i}`);
      r.retry("x", 1);
      r.longTask(60);
    }
    expect(r.requests.length).toBe(r.requests.max);
    expect(r.errors.length).toBe(r.errors.max);
    expect(r.retries.length).toBe(r.retries.max);
    expect(r.longTasks.length).toBe(r.longTasks.max);
    expect(r.seconds().length).toBeLessThanOrEqual(120);
  });
});

describe("commits and the idle-loop flag", () => {
  it("counts the root's commits by second, and each pane's", () => {
    const { r, c } = clocked();
    for (let s = 0; s < 3; s++) {
      for (let i = 0; i < 4; i++) {
        r.commit(ROOT, 1);
        r.commit("transcript", 0.5);
      }
      c.t += 1000;
    }
    expect(r.totalCommits).toBe(12);
    expect(r.comps.get("transcript")!.commits).toBe(12);
    expect(r.rate("commits", 3)).toBe(4);
  });
  it("flags commits that go on with nothing coming in", () => {
    const { r, c } = clocked();
    for (let s = 0; s < 6; s++) {
      for (let i = 0; i < 30; i++) {
        r.commit(ROOT, 0.2);
        r.commit("session", 0.2);
      }
      c.t += 1000;
    }
    const f = r.flags().find((x) => x.id === "idle-loop");
    expect(f?.level).toBe("red");
    expect(f?.text).toContain("session");
    expect(r.idleCommits().rate).toBeGreaterThan(IDLE_LOOP);
  });
  it("does not flag commits that follow what came in", () => {
    const { r, c } = clocked();
    for (let s = 0; s < 6; s++) {
      r.frame("ws", "/h/x/a/dun/acp", "in", 100); // a session streaming
      for (let i = 0; i < 30; i++) r.commit(ROOT, 0.2);
      c.t += 1000;
    }
    expect(r.flags().some((x) => x.id === "idle-loop")).toBe(false);
  });
  it("does not flag a quiet desk, nor a clock that ticks once a second", () => {
    const { r, c } = clocked();
    for (let s = 0; s < 10; s++) {
      r.commit(ROOT, 0.2);
      c.t += 1000;
    }
    expect(r.flags()).toEqual([]);
  });
});

describe("sockets", () => {
  it("flags a reconnect loop", () => {
    const { r, c } = clocked();
    for (let i = 0; i < RECONNECT_LOOP; i++) {
      r.sockOpen("ws", "/h/x/a/dun/acp");
      r.sockClose("ws", "/h/x/a/dun/acp", 1006, "gone");
      c.t += 2000;
    }
    const f = r.flags().find((x) => x.id.startsWith("reconnect-"));
    expect(f?.level).toBe("red");
    expect(f?.text).toContain("1006");
  });
  it("counts frames and bytes each way", () => {
    const { r } = clocked();
    r.sockOpen("relay", "wss://relay.example/relay/dev/abc");
    r.frame("relay", "wss://relay.example/relay/dev/abc", "in", 10);
    r.frame("relay", "wss://relay.example/relay/dev/abc", "out", 4);
    const s = [...r.socks.values()][0];
    expect([s.open, s.inFrames, s.inBytes, s.outFrames, s.outBytes]).toEqual([1, 1, 10, 1, 4]);
  });
});

describe("clear", () => {
  it("forgets what was recorded but keeps open sockets", () => {
    const { r } = clocked();
    r.sockOpen("ws", "/a");
    r.request({ via: "http", method: "GET", url: "/x", status: 200, ms: 1, bytes: 1 });
    r.commit(ROOT, 1);
    r.clear();
    expect(r.requests.length).toBe(0);
    expect(r.totalCommits).toBe(0);
    expect([...r.socks.values()][0].open).toBe(1);
  });
});
