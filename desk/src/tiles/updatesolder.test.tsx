// @vitest-environment happy-dom
// An older host's Updates (Carl 2026-12-29: "Couldn't read updates: Cannot
// query field "check" on type "dun_SelfStatus""; docs/dun-acp.md "The
// desk against an older host"): its /api/ refuses the document for a field
// it lacks, the client sends the op's older document, and the screen shows
// everything else, with Update dun-acp enabled; no check line, no Roll back.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { resetGql } from "../gql/client";
import { OLDER } from "../gql/older";
import type { HostInfo } from "../hosts";
import { SelfLine, useUpdates } from "./Updates";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

/** What a gateway from before SelfStatus.check answers: graphql-go's validation errors for the fields it lacks, else the answer. */
function olderHost(posts: string[]) {
  return vi.fn(async (_url: string, init?: RequestInit) => {
    const b = JSON.parse(String(init?.body));
    const q: string = b.query;
    posts.push(q);
    if (/\bcheck \{|canRollback|rollbackWhy/.test(q))
      return new Response(JSON.stringify({ errors: [{ message: 'Cannot query field "check" on type "dun_SelfStatus".' }, { message: 'Cannot query field "canRollback" on type "dun_SelfStatus".' }] }));
    const op = /\{\s*dun\s*\{\s*v1\s*\{\s*(\w+)/.exec(q)![1];
    const self = { current: "v0.26.0-rc.2.dev.682", latest: "v0.27.0", state: "available", release: true, auto: false, canRun: true, channel: "release" };
    return new Response(JSON.stringify({ data: { dun: { v1: { [op]: { available: "1", installs: [], self } } } } }));
  });
}

function Self({ h }: { h: HostInfo }) {
  return <SelfLine u={useUpdates(h)} />;
}

afterEach(() => {
  resetGql();
  vi.unstubAllGlobals();
});

describe("an older host's Updates", () => {
  it("reads with the older document: Update dun-acp is enabled, no check line, no Roll back, and Update sends the older mutation", async () => {
    const posts: string[] = [];
    vi.stubGlobal("fetch", olderHost(posts));
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const h = { name: "mac", reachable: true, agents: [], updates: { available: 1 }, version: "v0.26.0-rc.2.dev.682" } as unknown as HostInfo;
    await act(async () => root.render(<Self h={h} />));
    await vi.waitFor(() => expect(el.textContent).toContain("dun-acp v0.27.0 is out"));
    expect(posts.slice(0, 2)).toEqual([expect.stringContaining("check {"), OLDER.Updates]);
    expect(el.textContent).not.toContain("check");
    expect(el.textContent).not.toContain("Roll back");
    const update = [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === "Update dun-acp")!;
    expect(update.disabled).toBe(false);
    const before = posts.length;
    await act(async () => update.click());
    await vi.waitFor(() => expect(posts.slice(before)).toContain(OLDER.UpdateSelf));
    act(() => root.unmount());
  });
});
