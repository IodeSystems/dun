// @vitest-environment happy-dom
// A chat's link up (tiles/UpLink.tsx): its parent and root as links, then
// how many children it has (6a: the hierarchy from one parent field).
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { UpLink } from "./UpLink";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const up = [
  { id: "c1", title: "Coordinate", agent: "dun", sessionId: "c1", cwd: "/w" },
  { id: "o1", title: "Own the API", agent: "dun", sessionId: "o1", cwd: "/w/api" },
];

it("links the root and the parent, then counts the children", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(<UpLink host="hz" up={up} kids={2} phone={false} />));
  expect([...host.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Coordinate", "Own the API"]);
  expect(host.textContent).toBe("Coordinate › Own the API › 2 children");
  act(() => root.render(<UpLink host="hz" up={[]} kids={1} phone={false} />));
  expect(host.textContent).toBe("1 child");
  act(() => root.render(<UpLink host="hz" up={up} kids={0} phone />));
  expect(host.textContent).toBe("‹ Own the API");
  act(() => root.render(<UpLink host="hz" up={up} kids={3} phone />));
  expect(host.textContent).toBe("‹ Own the API · 3 children");
  act(() => root.unmount());
});
