import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it } from "vitest";
import { applyNotes, applyUpdate, newSession, type Item, type Session, type ToolCall } from "../session";
import { blockAt, breakdown, durText, groupLog, peek, summarize, summaryText, type Block } from "./groups";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const fold = await import("./fold");
const { ToolRun } = await import("./ToolRun");

const user = (text = "go"): Item => ({ kind: "user", text });
const agent = (text = "ok"): Item => ({ kind: "agent", text });
const thought = (text = "hm"): Item => ({ kind: "thought", text });
const tool = (id: string): Item => ({ kind: "tool", id });
const note = (): Item => ({ kind: "note", text: "n" });

// A block as a short string: i3 an item at 3, r1-4/2 a run of items 1..3 with two calls.
const show = (bs: Block[]) => bs.map((b) => (b.kind === "item" ? `i${b.at}` : `r${b.start}-${b.end}/${b.calls}`)).join(" ");

describe("runs of tool calls", () => {
  it("groups consecutive calls; prose and the person's messages end a run", () => {
    const items = [user(), tool("a"), tool("b"), tool("c"), agent(), tool("d"), user(), tool("e"), tool("f")];
    expect(show(groupLog(null, items).blocks)).toBe("i0 r1-4/3 i4 r5-6/1 i6 r7-9/2");
  });
  it("folds thoughts between and after calls into the run; one before the first stays itself", () => {
    const items = [user(), thought(), tool("a"), thought(), tool("b"), thought(), agent()];
    expect(show(groupLog(null, items).blocks)).toBe("i0 i1 r2-6/2 i6");
  });
  // Carl 2026-12-22: dund's "Not from the person" nudges are not conversation.
  it("folds dun's own messages to the model (auto) into the run they sit in", () => {
    const auto: Item = { kind: "user", text: "[dun-acp] Not from the person: name this session", auto: true };
    const items = [user(), tool("a"), auto, tool("b"), agent()];
    expect(show(groupLog(null, items).blocks)).toBe("i0 r1-4/2 i4");
  });
  it("a lone call is a run of one", () => {
    expect(show(groupLog(null, [user(), tool("a"), agent()]).blocks)).toBe("i0 r1-2/1 i2");
  });
  it("notes and forms end a run", () => {
    const items: Item[] = [tool("a"), note(), tool("b"), { kind: "form", formId: "f", message: "?" }, tool("c")];
    expect(show(groupLog(null, items).blocks)).toBe("r0-1/1 i1 r2-3/1 i3 r4-5/1");
  });
  it("never crosses the last /clear", () => {
    const items = [tool("a"), tool("b"), tool("c"), tool("d")];
    expect(show(groupLog(null, items, 2).blocks)).toBe("r0-2/2 r2-4/2");
  });
  it("finds the block showing an item (the log's window)", () => {
    const g = groupLog(null, [user(), tool("a"), tool("b"), tool("c"), agent()]);
    expect(blockAt(g.blocks, 0)).toBe(0);
    expect(blockAt(g.blocks, 2)).toBe(1); // inside the run: the run is drawn whole
    expect(blockAt(g.blocks, 4)).toBe(2);
    expect(blockAt(g.blocks, 5)).toBe(3); // past the end
  });

  it("grows incrementally to what a walk of the whole log gives", () => {
    // Random streams of items, added a few at a time (and the last replaced,
    // as a streamed chunk does); each step equals a fresh walk.
    let seed = 7;
    const rnd = () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
    const make = (): Item => {
      const r = rnd();
      return r < 0.45 ? tool("t" + Math.floor(rnd() * 1e6)) : r < 0.65 ? thought() : r < 0.8 ? agent() : r < 0.9 ? user() : note();
    };
    for (let run = 0; run < 50; run++) {
      let items: Item[] = [];
      let g = groupLog(null, items);
      let cleared = 0;
      for (let step = 0; step < 40; step++) {
        items = items.slice();
        if (items.length && rnd() < 0.3) items[items.length - 1] = { ...items[items.length - 1] } as Item; // a chunk joined
        const n = Math.floor(rnd() * 4);
        for (let k = 0; k < n; k++) items.push(make());
        if (rnd() < 0.05) cleared = items.length; // a /clear
        g = groupLog(g, items, cleared);
        expect(show(g.blocks)).toBe(show(groupLog(null, items, cleared).blocks));
      }
    }
  });
  it("keeps the blocks before the last run as they were (no re-walk)", () => {
    const items = [user(), tool("a"), tool("b"), agent(), tool("c")];
    const g = groupLog(null, items);
    const g2 = groupLog(g, [...items, thought(), tool("d")]);
    expect(g2.blocks.slice(0, 3)).toEqual(g.blocks.slice(0, 3));
    expect(g2.blocks[0]).toBe(g.blocks[0]);
    expect(show(g2.blocks)).toBe("i0 r1-3/2 i3 r4-7/2");
  });
  it("starts over for another log (a reload) or a shorter one", () => {
    const g = groupLog(null, [tool("a"), tool("b")]);
    expect(show(groupLog(g, [user(), tool("a"), tool("b")]).blocks)).toBe("i0 r1-3/2");
    expect(show(groupLog(g, [tool("a")]).blocks)).toBe("r0-1/1");
  });
  it("a session's log groups as its updates arrive", () => {
    let s = newSession("s", "a", "/w");
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: { type: "text", text: "go" } });
    let g = groupLog(null, s.items);
    for (let i = 0; i < 5; i++) {
      s = applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "c" + i, title: "Read " + i, kind: "read", status: "in_progress" });
      g = groupLog(g, s.items);
      s = applyUpdate(s, { sessionUpdate: "agent_thought_chunk", content: { type: "text", text: "next" } });
      g = groupLog(g, s.items);
    }
    expect(show(g.blocks)).toBe("i0 r1-11/5");
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "done" } });
    expect(show(groupLog(g, s.items).blocks)).toBe("i0 r1-11/5 i11");
  });
});

const call = (id: string, kind: string, status = "completed", extra: Partial<ToolCall> = {}): ToolCall => ({ id, title: "T " + id, kind, status, content: [], locations: [], ...extra });

describe("a run's summary", () => {
  it("counts, breaks down by kind (most first), failures and images", () => {
    const calls = [call("1", "read"), call("2", "read"), call("3", "edit"), call("4", "execute", "failed"), call("5", "read"), call("6", "search"), call("7", "weird")];
    const s = summarize(calls, 3);
    expect(s.calls).toBe(7);
    expect(breakdown(s)).toBe("3 reads · 1 edit · 1 run · 1 other · 1 search");
    expect(s.failed).toBe(1);
    expect(summaryText(s)).toBe("7 tool calls · 3 reads · 1 edit · 1 run · 1 other · 1 search · 1 failed · 3 images");
  });
  it("leaves the breakdown out when the calls are all of one kind", () => {
    expect(summaryText(summarize([call("1", "execute"), call("2", "execute")]))).toBe("2 tool calls");
  });
  it("names the call running now: the last unfinished one", () => {
    const s = summarize([call("1", "read"), call("2", "execute", "in_progress"), call("3", "edit", "pending")]);
    expect(s.running?.id).toBe("3");
  });
  it("times a run only when every call was timed", () => {
    expect(summarize([call("1", "read", "completed", { started: 1000, ended: 3000 }), call("2", "read", "completed", { started: 3000, ended: 73000 })]).ms).toBe(72000);
    expect(summarize([call("1", "read", "completed", { started: 1000, ended: 3000 }), call("2", "read")]).ms).toBeUndefined();
    expect(summarize([call("1", "read", "in_progress", { started: 1000 })], 0, 5000).ms).toBe(4000);
    expect(durText(72000)).toBe("1m 12s");
    expect(durText(850)).toBe("850ms");
    expect(durText(4200)).toBe("4.2s");
  });
  it("peeks at the last lines of a running call's output", () => {
    expect(peek(call("1", "execute", "in_progress", { content: [{ type: "text", text: "a\nb\n\nc\nd\n" }] }))).toEqual(["b", "c", "d"]);
  });
  it("live calls are timed; replayed ones are not", () => {
    let s = newSession("s", "a", "/w");
    const tc = (u: any, now?: number) => (s = applyNotes(s, [{ method: "session/update", params: { update: u } }], now));
    tc({ sessionUpdate: "tool_call", toolCallId: "x", title: "Run", kind: "execute", status: "in_progress" }, 1000);
    tc({ sessionUpdate: "tool_call_update", toolCallId: "x", content: [] }, 2000);
    expect(s.tools.x.started).toBe(1000);
    expect(s.tools.x.ended).toBeUndefined();
    tc({ sessionUpdate: "tool_call_update", toolCallId: "x", status: "completed" }, 4000);
    expect(s.tools.x.ended).toBe(4000);
    tc({ sessionUpdate: "tool_call", toolCallId: "y", title: "Run", kind: "execute", status: "completed" });
    expect(s.tools.y.started).toBeUndefined();
  });
  it("a pending call is timed from its update to in_progress", () => {
    let s = newSession("s", "a", "/w");
    const tc = (u: any, now?: number) => (s = applyNotes(s, [{ method: "session/update", params: { update: u } }], now));
    tc({ sessionUpdate: "tool_call", toolCallId: "a", title: "Run", kind: "execute", status: "pending" }, 1000);
    tc({ sessionUpdate: "tool_call", toolCallId: "b", title: "Run", kind: "execute", status: "pending" }, 1000);
    tc({ sessionUpdate: "tool_call_update", toolCallId: "a", status: "in_progress" }, 2000);
    expect(s.tools.a.started).toBe(2000);
    expect(s.tools.b.started).toBeUndefined();
    tc({ sessionUpdate: "tool_call_update", toolCallId: "a", status: "completed" }, 5000);
    tc({ sessionUpdate: "tool_call_update", toolCallId: "b", status: "in_progress" }, 5000);
    tc({ sessionUpdate: "tool_call_update", toolCallId: "b", status: "completed" }, 6000);
    expect([s.tools.a.started, s.tools.a.ended, s.tools.b.started, s.tools.b.ended]).toEqual([2000, 5000, 5000, 6000]);
  });
});

describe("drawing a run", () => {
  beforeEach(() => fold.resetFolds());
  const entries = (cs: ToolCall[]) => cs.map((t, i) => ({ at: i + 1, t }));
  const draw = (cs: ToolCall[], props: Partial<{ live: boolean; askId: string; skey: string }> = {}) =>
    renderToStaticMarkup(<ToolRun skey={props.skey ?? "k"} entries={entries(cs)} cwd="/w" host="h" live={!!props.live} askId={props.askId} />);

  it("is one line, shut, with the count and the kinds", () => {
    const h = draw([call("1", "read"), call("2", "read"), call("3", "edit")]);
    expect(h).toContain("3 tool calls");
    expect(h).toContain("2 reads · 1 edit");
    expect(h).toContain('aria-expanded="false"');
    expect(h).not.toContain("T 1"); // the calls are behind the line
  });
  it("says what runs now while the run is live, with its output's tail", () => {
    const h = draw([call("1", "read"), call("2", "execute", "in_progress", { title: "Run tests", content: [{ type: "text", text: "ok a\nok b\n" }] })], { live: true });
    // On the run's one line: the call running now and its output's last line.
    const line = h.slice(h.indexOf('class="trunMain"'), h.indexOf("</button>"));
    expect(line).toContain("Run tests");
    expect(line).toContain("ok b");
    expect(line).not.toContain("ok a");
    expect(h).toContain("tspin");
    expect(h).not.toContain("kbar"); // no bar
    expect(h).not.toContain("trunNow"); // no second line
    // Not live (the turn ended without finishing it): the kinds it made, no spinner.
    const done = draw([call("1", "read"), call("2", "execute", "in_progress")]);
    expect(done).toContain("1 run · 1 read");
    expect(done).not.toContain("tspin");
  });
  it("says the thought streaming now, by its title, on the same line", () => {
    const h = renderToStaticMarkup(
      <ToolRun skey="k" entries={[{ at: 1, t: call("1", "read") }, { at: 2, t: call("2", "read") }, { at: 3, thought: "**Checking the logs**\nsome words" }]} cwd="/w" host="h" live active />,
    );
    const line = h.slice(h.indexOf('class="trunMain"'), h.indexOf("</button>"));
    expect(line).toContain("Checking the logs");
    // Folded even while its turn runs (Carl 2026-12-12): its text waits for a click.
    expect(h).not.toContain('class="think live open"');
    expect(h).not.toContain("some words");
    // Its turn over (and let go): the run is its line.
    const after = renderToStaticMarkup(<ToolRun skey="k" entries={[{ at: 1, t: call("1", "read") }, { at: 2, t: call("2", "read") }, { at: 3, thought: "**Checking the logs**\nsome words" }]} cwd="/w" host="h" live={false} />);
    expect(after).not.toContain("some words");
  });
  it("shows failed calls only through the failure marker: shut, the run is its line", () => {
    const h = draw([call("1", "read"), call("2", "execute", "failed", { title: "Run lint", content: [{ type: "text", text: "lint: 2 problems\nmore" }] }), call("3", "edit")]);
    expect(h).toContain("1 failed");
    expect(h).not.toContain("lint: 2 problems");
    expect(h).not.toContain("trunShown");
    expect(h).not.toContain("T 3");
  });
  it("opens the call a permission question is about, even shut", () => {
    const h = draw([call("1", "read"), call("2", "edit", "pending", { title: "Edit a.go" })], { askId: "2" });
    expect(h).toContain("Edit a.go");
    expect(h).toContain("waiting for you");
  });
  it("Expand all opens every run and call; Collapse all shuts them; one opened stays", () => {
    const cs = [call("1", "read"), call("2", "edit")];
    fold.setAll("k", true);
    let h = draw(cs);
    expect(h).toContain('class="tool completed"'); // the full cards
    fold.setAll("k", false);
    h = draw(cs);
    expect(h).not.toContain("T 1");
    fold.setOpen("k", "run:1", true);
    h = draw(cs);
    expect(h).toContain("T 1"); // its lines, not cards
    expect(h).not.toContain('class="tool completed"');
    expect(draw(cs, { skey: "other" })).not.toContain("T 1"); // per session
  });
  it("draws a lone call as its own line, an edit with its counts, images as a chip", () => {
    const ed = call("e", "edit", "completed", { content: [{ type: "diff", path: "/w/a.go", oldText: "a\nb\n", newText: "a\nc\nd\n" }] });
    let h = draw([ed]);
    expect(h).toContain("tline");
    expect(h).toContain("+2");
    expect(h).toContain("−1");
    const img = call("i", "other", "completed", { content: [{ type: "image", img: { kind: "path", path: "/w/s.png" } }, { type: "image", img: { kind: "path", path: "/w/t.png" } }] });
    h = draw([img]);
    expect(h).toContain("2 images");
    h = draw([img, call("x", "read")]);
    expect(h).toContain("2 images");
  });
});

describe("the setting", () => {
  it("is kept in the browser", () => {
    fold.setView("expanded");
    expect(localStorage.getItem(fold.VIEW_KEY)).toBe("expanded");
    fold.resetFolds(); // as a new page reads it
    expect(fold.getView()).toBe("expanded");
    fold.setView("grouped");
    fold.resetFolds();
    expect(fold.getView()).toBe("grouped");
  });
  it("expansion lasts per session until changed", () => {
    fold.resetFolds();
    fold.setOpen("s1", "run:a", true);
    expect(fold.isOpen("s1", "run:a")).toBe(true);
    expect(fold.isOpen("s2", "run:a")).toBe(false);
    fold.setAll("s1", false);
    expect(fold.isOpen("s1", "run:a")).toBe(false);
  });
});

export type { Session };
