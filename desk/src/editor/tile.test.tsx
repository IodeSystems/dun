/**
 * @vitest-environment happy-dom
 */
// The raw/rendered switch is the only control the editor's status bar gains,
// and only on a markdown file. EditorTile is rendered over the DOM with
// ./buffers and ../store mocked, so no CodeMirror, gateway or store runs:
// happy-dom gives the DOM (react-dom/server's route does not — useTick's
// useSyncExternalStore wants one), and the assertions count the bar's
// controls against the fake buffer's mode, so a switch that does nothing
// fails them.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import type { EditorWin } from "./open";
import { bump } from "./state";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("../store", () => ({
  useStore: (sel: (s: { mode: string; switcher: boolean }) => unknown) => sel({ mode: "", switcher: false }),
}));

const registry = new Map<string, ReturnType<typeof fakeBuffer>>();
vi.mock("./buffers", () => ({
  buffer: (_host: string, path: string) => {
    if (!registry.has(path)) registry.set(path, fakeBuffer(path));
    return registry.get(path)!;
  },
  release: () => {},
}));

/** The buffer's shape the tile reads, with a mode the switch moves. */
function fakeBuffer(path: string) {
  const md = /\.(md|markdown)$/i.test(path);
  let mode: "rendered" | "raw" = md ? "rendered" : "raw";
  return {
    loaded: Promise.resolve(),
    state: null, // the tile's effect returns early: no EditorView is made
    view: null,
    status: () => "clean" as const,
    saving: false,
    note: undefined,
    error: undefined,
    conflict: null,
    gotoPending: () => {},
    save: () => {},
    takeTheirs: () => {},
    endMerge: () => {},
    mode: () => mode,
    setMode: (m: "rendered" | "raw") => {
      if (!md) return; // a non-markdown buffer offers no mode
      mode = m;
      bump();
    },
  };
}

const { default: EditorTile } = await import("./EditorTile");

function renderTile(path: string) {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  const win: EditorWin = { id: "e1", kind: "editor", host: "h", path };
  act(() => {
    root.render(<EditorTile win={win} focused={false} />);
  });
  return container;
}

/** The bar's controls: the Vim and Save controls it has today, and any the
 * editor adds for the file. */
const controls = (c: HTMLElement) => Array.from(c.querySelectorAll<HTMLElement>(".estatus input, .estatus button"));
const isSwitch = (el: HTMLElement) => el.closest("label")?.textContent?.includes("Rendered") ?? false;

describe("the switch is the only new control", () => {
  it("a markdown file's bar adds exactly one control — the raw/rendered switch — beside Vim and Save", () => {
    const c = renderTile("/ws/notes.md");
    const ctrls = controls(c);
    expect(ctrls).toHaveLength(3); // Vim, Save, and the switch — nothing else
    expect(ctrls.filter((el) => !isSwitch(el))).toHaveLength(2); // Vim and Save, as today
    const sw = ctrls.find(isSwitch)!;
    expect((sw as HTMLInputElement).checked).toBe(true); // the file opens rendered
    act(() => {
      (sw as HTMLInputElement).click();
    });
    expect(registry.get("/ws/notes.md")!.mode()).toBe("raw"); // the switch flips the buffer's mode
    expect((sw as HTMLInputElement).checked).toBe(false);
  });
});

describe("a file that is not markdown keeps today's editor", () => {
  it("main.go's bar shows the same controls as today, and no switch", () => {
    const c = renderTile("/ws/main.go");
    const ctrls = controls(c);
    expect(ctrls).toHaveLength(2); // Vim and Save — today's controls, unchanged
    expect(ctrls.some(isSwitch)).toBe(false); // no mode switch is offered
    expect(registry.get("/ws/main.go")!.mode()).toBe("raw");
  });
});