// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { caretOnClick } from "./clickfocus";

function tile(html: string) {
  const root = document.createElement("div");
  root.innerHTML = html;
  document.body.appendChild(root);
  return root;
}
const none = { isCollapsed: true, toString: () => "" } as unknown as Selection;
const some = { isCollapsed: false, toString: () => "copied" } as unknown as Selection;

describe("caretOnClick", () => {
  it("a click on plain transcript text takes the caret to the prompt", () => {
    const r = tile(`<div class="log"><p id="t">hello</p></div>`);
    expect(caretOnClick(r.querySelector("#t"), r, none)).toBe(true);
  });
  it("not on a button, a link, a field, a summary or anything with a tabindex", () => {
    const r = tile(`<button id="b"><span id="bi">x</span></button><a id="a" href="#">l</a><input id="i"><details><summary id="s">s</summary></details><div tabindex="0" id="ti">t</div>`);
    for (const id of ["b", "bi", "a", "i", "s", "ti"]) expect(caretOnClick(r.querySelector("#" + id), r, none), id).toBe(false);
  });
  it("not when the click ended a text selection", () => {
    const r = tile(`<p id="t">hello</p>`);
    expect(caretOnClick(r.querySelector("#t"), r, some)).toBe(false);
  });
  it("not for a target outside the tile", () => {
    const r = tile(`<p>x</p>`);
    const out = document.createElement("p");
    expect(caretOnClick(out, r, none)).toBe(false);
  });
});
