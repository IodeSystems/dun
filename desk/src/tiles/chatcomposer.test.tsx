// @vitest-environment happy-dom
// One draft per chat (docs/dun-acp.md "The phone shell"; Carl 2026-12-27):
// drafts.ts is the draft's one writer, so two composers on one chat (a
// phone screen's foot under Page and under Chat; a tile and a popout)
// show one text and one set of attachments, and a send clears both. A
// chat not made yet (pending) has its draft under its own key.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as drafts from "../drafts";
import { ChatComposer } from "./ChatComposer";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  const s = newSession("d0", "dun", "/w/site", "hz");
  store.set({ host: "hz", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, mru: [], phone: true });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  drafts.dropDraft("hz/dun/d0");
  drafts.dropDraft("pending:hz:item");
});

/** Types text into box as a person does: the value, then the input event React reads. */
function type(box: HTMLTextAreaElement, text: string) {
  const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  act(() => {
    set.call(box, text);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("two composers on one chat", () => {
  it("show one draft: a word typed in one is in the other, an attachment too, and both clear together", () => {
    act(() =>
      root.render(
        <>
          <div className="a"><ChatComposer skey="hz/dun/d0" discussion about="links.json" /></div>
          <div className="b"><ChatComposer skey="hz/dun/d0" discussion about="links.json" /></div>
        </>,
      ),
    );
    const [a, b] = [host.querySelector<HTMLTextAreaElement>(".a textarea")!, host.querySelector<HTMLTextAreaElement>(".b textarea")!];
    expect(a.id).not.toBe(b.id); // each field's id is its mount's own; its label names that one
    expect([a, b].map((t) => host.querySelector(`label[for="${CSS.escape(t.id)}"]`)?.parentElement === t.parentElement)).toEqual([true, true]);
    type(a, "is any link dead?");
    expect(b.value).toBe("is any link dead?");
    act(() => drafts.setDraft("hz/dun/d0", drafts.draftText("hz/dun/d0"), [{ id: "a1", name: "shot.png", mime: "image/png" } as any]));
    expect([...host.querySelectorAll(".a .cAtt .cName, .b .cAtt .cName")].map((e) => e.textContent)).toEqual(["shot.png", "shot.png"]);
    act(() => host.querySelector<HTMLButtonElement>(".b .cAtt .cX")!.click()); // removed in one, gone from both
    expect(host.querySelectorAll(".cAtt")).toHaveLength(0);
    expect(a.value).toBe("is any link dead?");
    act(() => drafts.setDraft("hz/dun/d0", "", []));
    expect([a.value, b.value]).toEqual(["", ""]);
    expect(drafts.hasDraft("hz/dun/d0")).toBe(false);
  });

  it("a chat not made yet: its draft is under its pending key, apart from any chat's", () => {
    const pending = { host: "hz", agent: "dun", cwd: "/w/site", onSend: () => {} };
    act(() =>
      root.render(
        <>
          <div className="a"><ChatComposer skey="pending:hz:item" discussion about="links.json" pending={pending} /></div>
          <div className="b"><ChatComposer skey="pending:hz:item" discussion about="links.json" pending={pending} /></div>
        </>,
      ),
    );
    type(host.querySelector<HTMLTextAreaElement>(".a textarea")!, "first words");
    expect(host.querySelector<HTMLTextAreaElement>(".b textarea")!.value).toBe("first words");
    expect(drafts.draftText("pending:hz:item")).toBe("first words");
    expect(drafts.draftText("hz/dun/d0")).toBe("");
  });

  it("the draft outlives the composer: unmounted and mounted again, the text is there", () => {
    act(() => root.render(<ChatComposer skey="hz/dun/d0" />));
    type(host.querySelector<HTMLTextAreaElement>("textarea")!, "half a thought");
    act(() => root.render(<></>));
    act(() => root.render(<ChatComposer skey="hz/dun/d0" />));
    expect(host.querySelector<HTMLTextAreaElement>("textarea")!.value).toBe("half a thought");
  });
});
