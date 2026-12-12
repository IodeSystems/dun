// @vitest-environment happy-dom
// The composer bar's "⋮" menu (tiles/CBar.tsx; docs/dun-acp.md, "The
// composer's bar"): a labelled row per thing the bar gave up; ↑ ↓ Home End
// move, Enter or → opens a select's choices, Enter picks one, ← or Esc go
// back, Esc closes and gives ⋮ the focus back.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { MoreMenu } from "./CBar";
import type { Row } from "./cbar";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let got: string[];
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  got = [];
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const rows = (): Row[] => [
  { kind: "action", label: "MCP servers & rules", onSelect: () => got.push("mcp") },
  {
    kind: "sub",
    label: "Model",
    value: "Opus",
    rows: [
      { kind: "head", label: "Anthropic" },
      { kind: "check", radio: true, label: "Sonnet", checked: false, onSelect: () => got.push("model=sonnet") },
      { kind: "check", radio: true, label: "Opus", checked: true, onSelect: () => got.push("model=opus") },
    ],
  },
  { kind: "action", label: "Off", disabled: true, onSelect: () => got.push("off") },
  { kind: "info", label: "Usage: 12k / 262k (5%)" },
];

const btn = () => host.querySelector<HTMLButtonElement>('button[aria-label="More"]')!;
const menu = () => host.querySelector<HTMLElement>('[role="menu"]');
const focused = () => (document.activeElement as HTMLElement | null)?.getAttribute("aria-label") ?? document.activeElement?.textContent?.trim();
const key = (k: string) => act(() => void document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })));

function render() {
  act(() => root.render(<MoreMenu rows={rows()} />));
}

describe("the ⋮ menu", () => {
  it("is a menu button: More, haspopup menu, drawn as three dots stacked", () => {
    render();
    expect(btn().getAttribute("aria-haspopup")).toBe("menu");
    expect(btn().getAttribute("aria-expanded")).toBe("false");
    expect(btn().querySelectorAll("svg circle").length).toBe(3);
    const cy = [...btn().querySelectorAll("svg circle")].map((c) => c.getAttribute("cy"));
    const cx = new Set([...btn().querySelectorAll("svg circle")].map((c) => c.getAttribute("cx")));
    expect(cx.size).toBe(1); // vertical: one column
    expect(new Set(cy).size).toBe(3);
  });
  it("opens on a click with the first row focused; the rows are labelled", () => {
    render();
    act(() => btn().click());
    expect(btn().getAttribute("aria-expanded")).toBe("true");
    expect(menu()).not.toBeNull();
    expect(focused()).toBe("MCP servers & rules");
    expect(host.querySelector('[aria-label="Model: Opus"]')).not.toBeNull();
    expect(menu()!.textContent).toContain("Usage: 12k / 262k");
  });
  it("moves with ↑ ↓ Home End, round, past the disabled and the text rows", () => {
    render();
    act(() => btn().click());
    key("ArrowDown");
    expect(focused()).toBe("Model: Opus");
    key("ArrowDown");
    expect(focused()).toBe("MCP servers & rules");
    key("ArrowUp");
    expect(focused()).toBe("Model: Opus");
    key("Home");
    expect(focused()).toBe("MCP servers & rules");
    key("End");
    expect(focused()).toBe("Model: Opus");
  });
  it("opens a select's choices on Enter at the current one, picks with Enter, closes and refocuses ⋮", () => {
    render();
    act(() => btn().click());
    key("ArrowDown");
    key("Enter");
    expect(menu()!.getAttribute("aria-label")).toBe("Model");
    expect(focused()).toBe("●Opus");
    key("ArrowUp");
    expect(focused()).toBe("○Sonnet");
    key("Enter");
    expect(got).toEqual(["model=sonnet"]);
    expect(menu()).toBeNull();
    expect(document.activeElement).toBe(btn());
  });
  it("goes back out of the choices with ← or Esc to the select's row, then Esc closes", () => {
    render();
    act(() => btn().click());
    key("ArrowDown");
    key("ArrowRight");
    expect(menu()!.getAttribute("aria-label")).toBe("Model");
    key("ArrowLeft");
    expect(menu()!.getAttribute("aria-label")).toBe("More");
    expect(focused()).toBe("Model: Opus");
    key("Enter");
    key("Escape");
    expect(focused()).toBe("Model: Opus");
    key("Escape");
    expect(menu()).toBeNull();
    expect(document.activeElement).toBe(btn());
    expect(got).toEqual([]);
  });
  it("chooses an action with Enter or Space", () => {
    render();
    act(() => btn().click());
    key(" ");
    expect(got).toEqual(["mcp"]);
    expect(menu()).toBeNull();
  });
  it("opens from the keyboard with ↓ (the first row) or ↑ (the last)", () => {
    render();
    btn().focus();
    key("ArrowUp");
    expect(focused()).toBe("Model: Opus");
    key("Escape");
    key("ArrowDown");
    expect(focused()).toBe("MCP servers & rules");
  });
  it("closes on a click away, and Tab closes it", () => {
    render();
    act(() => btn().click());
    act(() => void document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(menu()).toBeNull();
    act(() => btn().click());
    key("Tab");
    expect(menu()).toBeNull();
  });
});
