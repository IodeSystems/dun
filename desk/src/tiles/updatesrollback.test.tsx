// @vitest-environment happy-dom
// A dun-acp that failed its check (docs/relay.md "Checking an update"):
// dun-acp's line says why and offers Roll back on the right, which runs
// the mutation rollbackSelf (POST /updates/rollback).

import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const gql = vi.fn(async (..._args: unknown[]) => ({ dun: { v1: { rollbackSelf: { installs: [], available: "0", self: { current: "v0.30.0", state: "current", release: true, auto: true } } } } }));
vi.mock("../gql/client", async (orig) => ({
  ...(await orig<object>()),
  gql: (...args: unknown[]) => gql(...args),
  orOld: (_host: string, op: () => Promise<unknown>) => op(),
}));

import { RollbackSelfDocument } from "../gql/graphql";
import { updatesCall, type UpdatesAnswer } from "../updates";
import { SelfLine, type Updates } from "./Updates";

function answer(canRollback: boolean, rollbackWhy?: string): UpdatesAnswer {
  return {
    installs: [],
    available: 0,
    self: {
      current: "v0.31.0",
      state: "current",
      release: true,
      auto: true,
      check: { at: new Date().toISOString(), state: "failed", version: "v0.31.0", reason: "dun-acp v0.31.0 does not serve /sessions (503)" },
      canRollback,
      rollbackWhy,
    },
  } as UpdatesAnswer;
}

async function render(u: Updates) {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  await act(async () => root.render(<SelfLine u={u} />));
  return { el, root };
}

describe("a failed check", () => {
  it("says why, and Roll back, last on the line, asks the host to roll back", async () => {
    const acted = vi.fn();
    const { el, root } = await render({ ans: answer(true), busy: false, act: acted, refresh: () => {} });
    expect(el.textContent).toContain("dun-acp v0.31.0 failed its check: dun-acp v0.31.0 does not serve /sessions (503)");
    const buttons = [...el.querySelectorAll("button")];
    expect(buttons.at(-1)?.textContent?.trim()).toBe("Roll back");
    await act(async () => buttons.at(-1)!.click());
    expect(acted).toHaveBeenCalledWith("rollback");
    act(() => root.unmount());
  });

  it("where it cannot roll back, says why and offers no button", async () => {
    const { el, root } = await render({ ans: answer(false, "dun-acp can't write /opt/dun-app here"), busy: false, act: vi.fn(), refresh: () => {} });
    expect(el.textContent).toContain("Can't roll back from here: dun-acp can't write /opt/dun-app here");
    expect([...el.querySelectorAll("button")].some((b) => b.textContent?.includes("Roll back"))).toBe(false);
    act(() => root.unmount());
  });

  it("the act rollback is the mutation rollbackSelf", async () => {
    const a = await updatesCall("hz", "rollback");
    expect(gql.mock.calls[0][1]).toBe(RollbackSelfDocument);
    expect(a.self.current).toBe("v0.30.0");
  });
});
