// @vitest-environment happy-dom
// The settings' row "Agents may run scripts on any site": read from each
// reachable host's /browser/settings, off by default. On is the person's
// approval of a system change (no PATCH turns it on); off is a PATCH; a
// host in no system cannot turn it on; a host from before the setting
// (404) is not shown.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fromB64 } from "../relay/bytes";
import * as store from "../store";
import { noSystemWords, SCRIPTS_EXPOSES, SCRIPTS_LABEL, ScriptSettings, scriptsQuestion } from "./ScriptSettings";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const calls: { path: string; method: string; body?: string }[] = [];
let answers: Record<string, { scriptsAnySite: boolean; subject?: string; system?: boolean } | null> = {};
vi.mock("../net", () => ({
  gwFetch: async (path: string, init?: RequestInit) => {
    calls.push({
      path,
      method: init?.method ?? "GET",
      body: init?.body as string | undefined,
    });
    const host = path.split("/")[2];
    const v = answers[host];
    if (v === null || v === undefined) return new Response("", { status: 404 });
    if (init?.method === "PATCH") {
      if (JSON.parse(init.body as string).scriptsAnySite) return new Response("the person turns this on", { status: 403 });
      v.scriptsAnySite = false;
    }
    return new Response(JSON.stringify(v), { status: 200 });
  },
}));
vi.mock("../hosts", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../hosts")>()),
  hostPath: (host: string, route: string) => `/h/${host}/${route}`,
}));
let approveProps: any;
vi.mock("../relay/Approve", () => ({
  Approve: (p: any) => {
    approveProps = p;
    return (
      <div className="approve">
        {p.children}
        <button onClick={p.onCancel}>Cancel</button>
        <button className="primary" onClick={() => p.onDone({})}>
          {p.action}
        </button>
      </div>
    );
  },
}));
vi.mock("../relay/app", async (orig) => ({
  ...(await orig<any>()),
  hostByLabel: () => ({ ref: { mailbox: "mbox-box" } }),
}));

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  calls.length = 0;
  approveProps = undefined;
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const hosts = (...names: string[]) =>
  store.set({
    hosts: names.map((name) => ({ name, reachable: true, agents: [] })) as any,
  });
const box = () => el.querySelector("input[type=checkbox]") as HTMLInputElement;
const button = (words: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === words) as HTMLButtonElement;

describe("ScriptSettings", () => {
  it("one host: off by default; on takes the person's approval, never a PATCH; off is a PATCH", async () => {
    answers = {
      box: {
        scriptsAnySite: false,
        subject: "browser.scripts.abc",
        system: true,
      },
    };
    hosts("box");
    await act(async () => root.render(<ScriptSettings />));
    expect(el.textContent).toContain(SCRIPTS_LABEL);
    expect(el.textContent).toContain(SCRIPTS_EXPOSES);
    expect(box().checked).toBe(false);

    await act(async () => box().click());
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);
    expect(el.textContent).toContain(scriptsQuestion("box"));
    expect(approveProps.at).toBe("mbox-box");
    expect(approveProps.ask.op).toBe("set");
    expect(approveProps.ask.subject).toBe("browser.scripts.abc");
    const v = JSON.parse(new TextDecoder().decode(fromB64(approveProps.ask.value)));
    expect(v.on).toBe(true);
    expect(v.request).toMatch(/^[0-9a-f]{24}$/);
    // Cancel: still off, nothing sent.
    await act(async () => button("Cancel").click());
    expect(box().checked).toBe(false);
    expect(el.querySelector(".approve")).toBeNull();

    // Approved: the host's log has it, so its answer says on.
    await act(async () => box().click());
    answers.box!.scriptsAnySite = true;
    await act(async () => button("Turn on").click());
    expect(box().checked).toBe(true);
    expect(el.querySelector(".approve")).toBeNull();
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);

    await act(async () => box().click());
    expect(calls.filter((c) => c.method === "PATCH")).toEqual([
      {
        path: "/h/box/browser/settings",
        method: "PATCH",
        body: '{"scriptsAnySite":false}',
      },
    ]);
    expect(box().checked).toBe(false);
  });

  it("approved but the host still says off: says so", async () => {
    answers = {
      box: {
        scriptsAnySite: false,
        subject: "browser.scripts.abc",
        system: true,
      },
    };
    hosts("box");
    await act(async () => root.render(<ScriptSettings />));
    await act(async () => box().click());
    await act(async () => button("Turn on").click());
    expect(box().checked).toBe(false);
    expect(el.querySelector("[role=alert]")?.textContent).toBe("box did not turn it on: try again.");
  });

  it("a host in no system: off, cannot be turned on, says why", async () => {
    answers = { box: { scriptsAnySite: false, system: false } };
    hosts("box");
    await act(async () => root.render(<ScriptSettings />));
    expect(box().disabled).toBe(true);
    expect(el.textContent).toContain(noSystemWords("box"));
  });

  it("two hosts: a row each, named; a host without the setting is left out", async () => {
    answers = {
      a: { scriptsAnySite: true, subject: "browser.scripts.a", system: true },
      b: { scriptsAnySite: false, subject: "browser.scripts.b", system: true },
      old: null,
    };
    hosts("a", "b", "old");
    await act(async () => root.render(<ScriptSettings />));
    const labels = [...el.querySelectorAll("label")].map((l) => l.textContent?.trim());
    expect(labels).toEqual([`${SCRIPTS_LABEL} on a`, `${SCRIPTS_LABEL} on b`]);
    expect([...el.querySelectorAll("input")].map((i) => (i as HTMLInputElement).checked)).toEqual([true, false]);
  });
});
