// @vitest-environment happy-dom
// A sub-agent report shows its resolution, not raw JSON (Carl 2026-12-30;
// docs/plan-format.md "Sub-agent report"): its closing block drawn as
// "Changed: N files" (folded to the list) and "Deviations:", in a chat
// message too (Markdown.tsx Fenced); the plan view's lead line from the
// step's status, its summary and its check (plans/ReportView.tsx).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { closingBlock, splitReport } from "./ReportBlock";
import { ReportView } from "../plans/ReportView";
import { reportLead, summaryOf } from "../plans/reportlead";
import { Markdown } from "./Markdown";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const block = '```json\n{"files_changed": ["a.go", "b.go"], "deviations": ["done when ran on one package"]}\n```';
const report = "Fixed the tow-source lookup.\n\nThe cache key was wrong.\n\n" + block + "\n";

describe("the closing block", () => {
  it("is an object of files_changed and deviations, nothing else", () => {
    expect(closingBlock('{"files_changed": ["a"], "deviations": []}')).toEqual({ files: ["a"], deviations: [] });
    expect(closingBlock('{"files_changed": ["a"]}')).toEqual({ files: ["a"], deviations: [] });
    expect(closingBlock('{"files_changed": ["a"], "other": 1}')).toBeUndefined();
    expect(closingBlock('{"deviations": [3]}')).toBeUndefined();
    expect(closingBlock("[1]")).toBeUndefined();
    expect(closingBlock("{")).toBeUndefined();
  });

  it("splits from the report's end", () => {
    const s = splitReport(report);
    expect(s.words).toBe("Fixed the tow-source lookup.\n\nThe cache key was wrong.");
    expect(s.closing).toEqual({ files: ["a.go", "b.go"], deviations: ["done when ran on one package"] });
    expect(splitReport("no block").closing).toBeUndefined();
    expect(summaryOf(block)).toBe(""); // only the block: no summary
  });
});

describe("the lead line", () => {
  const pass = { command: "go test ./x", exit: 0, ok: true };
  it("says done, the summary and the check; not done and why", () => {
    expect(reportLead({ status: "done", summary: "Fixed the lookup", check: pass })).toBe("Done: Fixed the lookup. Check `go test ./x` passed.");
    expect(reportLead({ status: "done", summary: "Done: fixed it.", check: { command: "go test ./x", exit: 2, ok: false } })).toBe("Done: fixed it. Check `go test ./x` failed (exit 2).");
    expect(reportLead({ status: "done", summary: "Fixed the lookup" })).toBe("Done: Fixed the lookup."); // no check known: no clause
    expect(reportLead({ status: "done", summary: "Fixed the lookup", check: { command: "", exit: 0, ok: false } })).toBe("Done: Fixed the lookup. No check."); // done when names no command
    expect(reportLead({ status: "done" }, "From the report")).toBe("Done: From the report.");
    expect(reportLead({ status: "blocked", reason: "the API is down", summary: "Fixed half" })).toBe("Not done: the API is down.");
    expect(reportLead({ status: "doing" })).toBe("Not done: its step is doing.");
  });
});

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("drawn", () => {
  it("a chat message draws the block as its two lists, the files folded", () => {
    act(() => root.render(<Markdown text={report} cwd="/w" host="h" />));
    expect(el.textContent).not.toContain("files_changed");
    const fold = el.querySelector<HTMLButtonElement>(".mdReport .mdFold")!;
    expect(fold.textContent).toBe("Changed: 2 files");
    expect(el.textContent).not.toContain("b.go");
    act(() => fold.click());
    expect(el.textContent).toContain("b.go");
    expect(el.textContent).toContain("Deviations:done when ran on one package");
  });

  it("the plan view leads with the resolution", () => {
    act(() => root.render(<ReportView step={{ status: "done", check: { command: "go test ./x", exit: 0, ok: true } }} report={report} cwd="/w" host="h" />));
    expect(el.querySelector(".plReportLead")!.textContent).toBe("Done: Fixed the tow-source lookup. Check `go test ./x` passed.");
    expect(el.textContent).toContain("The cache key was wrong.");
    expect(el.textContent).not.toContain("files_changed");
  });

  it("with the listing's summary and no report text, the lead alone", () => {
    act(() => root.render(<ReportView step={{ status: "done", summary: "Fixed it", check: { command: "make test", exit: 1, ok: false } }} cwd="/w" host="h" />));
    expect(el.textContent).toBe("Done: Fixed it. Check `make test` failed (exit 1).");
  });
});
