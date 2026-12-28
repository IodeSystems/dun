// @vitest-environment happy-dom
// A text file shows coloured by its language (Carl 2026-12-28: "No sql code
// syntax highlighter?"): TextShown's text view uses the messages'
// highlighter; a name with no known language stays as it is.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { TextShown } from "./TextShown";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const SQL = "select count(*) as episodes\nfrom bt_state;";

function shown(name: string, text: string) {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  act(() => root.render(<TextShown name={name} text={text} host="hz" cwd="/w" />));
  return { el, done: () => act(() => root.unmount()) };
}

describe("TextShown colours a text by its language", () => {
  it("a .sql file's keywords are coloured, its text unchanged", async () => {
    const { el, done } = shown("06_silence_ignition_gate.sql", SQL);
    await expect.poll(() => el.querySelector("pre span.tok-keyword")?.textContent, { timeout: 10_000 }).toBe("select");
    expect(el.querySelector("pre")!.textContent).toBe(SQL);
    done();
  });

  it("a name with no language stays plain", async () => {
    const { el, done } = shown("notes.unknownext", SQL);
    await act(async () => {});
    expect(el.querySelector("pre span")).toBeNull();
    expect(el.querySelector("pre")!.textContent).toBe(SQL);
    done();
  });
});
