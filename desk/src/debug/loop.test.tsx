// @vitest-environment happy-dom
// A render loop as the debug panel would have shown it (the session view's
// "flashing" bug was one): real React, its Profiler (prof.tsx), and the
// recorder on a clock the test moves a second at a time. A component that
// renders again from its own effect, with nothing coming in, is flagged; a
// quiet one is not; the panel's own renders are never counted.

import { act, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Prof } from "./prof";
import { rec, ROOT } from "./recorder";
import { Panel } from "./Panel";
import { buildReport } from "./report";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const clock = { t: 5_000_000 };
let budget = 0; // renders the loop may still do (a real one never stops)

/** Sets state from its own effect every render: the shape of a render loop. */
function Looping() {
  const [n, setN] = useState(0);
  useEffect(() => {
    if (budget-- > 0) setN((x) => x + 1);
  });
  return <div className="looping">{n}</div>;
}

function Quiet() {
  const [n] = useState(0);
  return <div>{n}</div>;
}

let host: HTMLDivElement;
beforeEach(() => {
  rec.clear();
  rec.now = () => clock.t;
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => host.remove());

/** Mounts c under the app's profiler and the transcript's, as the desk does. */
function mount(c: React.ReactNode) {
  const root = createRoot(host);
  act(() =>
    root.render(
      <Prof id={ROOT}>
        <Prof id="transcript">{c}</Prof>
      </Prof>,
    ),
  );
  return root;
}

describe("the idle-loop flag on a real React tree", () => {
  it("flags a component that loops", () => {
    const root = mount(<Looping />);
    for (let s = 0; s < 6; s++) {
      clock.t += 1000;
      budget = 20;
      act(() => {
        // Nothing came in this second: the loop's own effect keeps it rendering.
        budget--;
        root.render(
          <Prof id={ROOT}>
            <Prof id="transcript">
              <Looping />
            </Prof>
          </Prof>,
        );
      });
    }
    clock.t += 1000;
    const f = rec.flags().find((x) => x.id === "idle-loop");
    expect(f?.level).toBe("red");
    expect(f?.text).toContain("transcript");
    expect(rec.comps.get("transcript")!.commits).toBeGreaterThan(60);
    act(() => root.unmount());
  });

  it("does not flag a quiet one", () => {
    const root = mount(<Quiet />);
    for (let s = 0; s < 6; s++) clock.t += 1000;
    expect(rec.totalCommits).toBeLessThanOrEqual(2);
    expect(rec.flags().some((x) => x.id === "idle-loop")).toBe(false);
    act(() => root.unmount());
  });

  it("does not count the panel's own renders", () => {
    const root = mount(<Quiet />);
    const before = rec.totalCommits;
    const panelHost = document.createElement("div");
    document.body.append(panelHost);
    const panel = createRoot(panelHost); // its own root, as DebugTile.tsx mounts it
    act(() => panel.render(<Panel snap={() => buildReport(rec, false)} clear={() => {}} copy={async () => {}} download={() => {}} bug={() => {}} />));
    for (let i = 0; i < 5; i++) act(() => panel.render(<Panel snap={() => buildReport(rec, false)} clear={() => {}} copy={async () => {}} download={() => {}} bug={() => {}} />));
    expect(rec.totalCommits).toBe(before);
    expect(panelHost.textContent).toContain("Overview");
    act(() => panel.unmount());
    panelHost.remove();
    act(() => root.unmount());
  });
});
