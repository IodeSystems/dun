import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Diagram, GRACE_MS, REST_MS, type DiagramState } from "./diagram";
import type { Rendered } from "./mermaid";

// A stand-in for mermaid: a text that starts with "graph" and has an even
// number of lines draws; anything else does not parse.
const render = vi.fn(async (t: string): Promise<Rendered> => (t.startsWith("graph") && t.split("\n").length % 2 === 0 ? { svg: `<svg>${t}</svg>` } : { error: "Parse error on line 2" }));

function setup(shown: string | null = null) {
  const seen: DiagramState[] = [];
  const d = new Diagram(render, (s) => seen.push(s), shown);
  return { d, seen, last: () => seen[seen.length - 1] };
}

beforeEach(() => {
  vi.useFakeTimers();
  render.mockClear();
});
afterEach(() => vi.useRealTimers());

describe("a diagram block", () => {
  it("draws once the text rests", async () => {
    const { d, seen, last } = setup();
    d.set("graph TD");
    await vi.advanceTimersByTimeAsync(REST_MS - 10);
    d.set("graph TD\nA-->B"); // still streaming
    await vi.advanceTimersByTimeAsync(REST_MS - 10);
    expect(render).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(20);
    expect(render).toHaveBeenCalledTimes(1);
    expect(seen).toHaveLength(1);
    expect(last()).toEqual({ svg: "<svg>graph TD\nA-->B</svg>", stale: false, error: null });
  });

  it("keeps the last drawing while a newer partial text fails", async () => {
    const { d, last } = setup();
    d.set("graph TD\nA-->B");
    await vi.advanceTimersByTimeAsync(REST_MS);
    d.set("graph TD\nA-->B\nB--"); // a partial line: does not parse
    await vi.advanceTimersByTimeAsync(REST_MS);
    expect(last()).toEqual({ svg: "<svg>graph TD\nA-->B</svg>", stale: true, error: null });
    d.set("graph TD\nA-->B\nB-->C\nC-->D"); // the stream goes on, before the grace runs out
    await vi.advanceTimersByTimeAsync(REST_MS + GRACE_MS);
    expect(last()).toEqual({ svg: "<svg>graph TD\nA-->B\nB-->C\nC-->D</svg>", stale: false, error: null });
  });

  it("calls a text that rests failing an error, and shows no drawing", async () => {
    const { d, seen, last } = setup();
    d.set("graph TD\nA-->\n");
    await vi.advanceTimersByTimeAsync(REST_MS);
    expect(seen).toHaveLength(0); // no drawing yet, and not an error yet: the source shows
    await vi.advanceTimersByTimeAsync(GRACE_MS);
    expect(last()).toEqual({ svg: null, stale: false, error: "Parse error on line 2" });
  });

  it("drops a stale drawing for the error once the failing text rests", async () => {
    const { d, last } = setup();
    d.set("graph TD\nA-->B");
    await vi.advanceTimersByTimeAsync(REST_MS);
    d.set("graph TD\nA-->B\nnonsense");
    await vi.advanceTimersByTimeAsync(REST_MS);
    expect(last().stale).toBe(true);
    await vi.advanceTimersByTimeAsync(GRACE_MS);
    expect(last()).toEqual({ svg: null, stale: false, error: "Parse error on line 2" });
  });

  it("ignores a render that finishes after the text moved on", async () => {
    let finish!: (r: Rendered) => void;
    const slow = vi.fn(() => new Promise<Rendered>((r) => (finish = r)));
    const seen: DiagramState[] = [];
    const d = new Diagram(slow, (s) => seen.push(s));
    d.set("graph A");
    await vi.advanceTimersByTimeAsync(REST_MS);
    d.set("graph A\nB");
    finish({ svg: "<svg>old</svg>" });
    await vi.advanceTimersByTimeAsync(0);
    expect(seen).toHaveLength(0);
  });

  it("starts from a drawing already made, and says nothing once disposed", async () => {
    const { d, seen } = setup("<svg>known</svg>");
    expect(d.state).toEqual({ svg: "<svg>known</svg>", stale: false, error: null });
    d.set("graph TD\nA-->B\nbroken");
    await vi.advanceTimersByTimeAsync(REST_MS);
    expect(seen[0]).toEqual({ svg: "<svg>known</svg>", stale: true, error: null });
    d.dispose();
    await vi.advanceTimersByTimeAsync(GRACE_MS);
    expect(seen).toHaveLength(1);
  });
});
