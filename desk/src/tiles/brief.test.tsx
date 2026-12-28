// @vitest-environment happy-dom
// A discussion's brief is in its system prompt, not its conversation
// (Carl 2026-12-27; harness discuss.go): the bridge sends it marked
// dunacp/instructions {kind: "brief"} (internal/acp briefUpdate), and the
// chat shows it as one folded line at its top, "Brief · N lines", never
// as a message; the kickoff line is dun's quiet line, not the person's.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyNotes, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile, briefLine } from "./SessionTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

let host: HTMLDivElement;
let root: Root;
const sess = (id: string): Session => ({ ...applyNotes(newSession(id, "dun", "/w/api", "hz"), [], 0), title: id === "d0" ? "Write the parser" : undefined });
const hold = (...ss: Session[]) => store.set((st) => ({ sessions: { ...st.sessions, ...Object.fromEntries(ss.map((s) => [s.key, s])) } }));
const up = (content: object) => ({ method: "session/update", params: { update: { sessionUpdate: "user_message_chunk", content } } });

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-27T12:00:00Z"));
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("a discussion's brief", () => {
  it("counts its lines", () => {
    expect(briefLine("one")).toBe("Brief · 1 line");
    expect(briefLine("a\nb\n\nc\n")).toBe("Brief · 4 lines");
  });

  it("is one folded line at the top of its chat, not a message", () => {
    const text = "Discuss one item with the person: home.html.\n\nWhat you do:\n- Read it first.";
    const brief = up({ type: "text", text, _meta: { "dunacp/instructions": { kind: "brief", from: "its parent" } } });
    const kickoff = up({ type: "text", text: "[dun] The person opened this chat." });
    const said = up({ type: "text", text: "Make it dark" });
    hold(sess("d0"), applyNotes(sess("d0.1"), [brief, kickoff, said], 0));
    act(() => root.render(<SessionTile skey="hz/dun/d0.1" discussion />));
    const folds = host.querySelectorAll("details.brief");
    expect(folds).toHaveLength(1);
    const d = folds[0] as HTMLDetailsElement;
    expect(d.querySelector("summary")!.textContent).toBe("Brief · 4 lines");
    expect(d.hasAttribute("open")).toBe(false); // collapsed until clicked
    expect(d.textContent).toContain("Read it first.");
    // The person's own first message is theirs, not folded as a brief.
    const users = [...host.querySelectorAll(".msg.user")].map((m) => m.textContent);
    expect(users.some((u) => u?.includes("Make it dark"))).toBe(true);
    expect(users.some((u) => u?.includes("Discuss one item"))).toBe(false);
  });
});
