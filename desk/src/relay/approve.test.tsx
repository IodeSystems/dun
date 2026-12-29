// @vitest-environment happy-dom
// Approve (relay/Approve.tsx): a device with a passkey is asked for it
// first, the code a quiet link beside the action; a device with none
// types the code; a passkey cancelled (or refused by the host) turns the
// form to the code, and the code then approves the same change.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SysError } from "./syscalls";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let hasPasskey = true;
let approvals: unknown[] = [];
let gates: unknown[] = [];
let answer: (how: unknown) => Promise<unknown>;
let proposed = 0;

vi.mock("./app", () => ({
  useHostless: (f: (s: unknown) => unknown) => f({ view: { members: [{ you: true, passkey: hasPasskey ? "cred" : undefined }] } }),
  startChange: async () => {
    proposed++;
    return {
      hash: "h",
      summary: "rename",
      needs: ["approval"],
      host: "box",
      at: "mbox",
      done: null,
      approve: (how: unknown, gate?: unknown) => {
        approvals.push(how);
        gates.push(gate);
        return answer(how);
      },
    };
  },
}));
vi.mock("./passkey", async (orig) => ({ ...(await orig<typeof import("./passkey")>()), passkeysHere: () => true }));

const { Approve } = await import("./Approve");

let el: HTMLDivElement;
let root: Root;
let done: unknown[];

beforeEach(() => {
  hasPasskey = true;
  approvals = [];
  gates = [];
  proposed = 0;
  done = [];
  answer = async (how) => ({ approved: { hash: "h", summary: "rename", method: how === "passkey" ? "passkey" : "totp" }, approval: how });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});

afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const show = () =>
  act(async () => {
    root.render(<Approve ask={{ op: "rename", name: "x" }} action="Rename" onCancel={() => {}} onDone={(r) => void done.push(r)} autoFocus={false} />);
  });
const buttons = () => [...el.querySelectorAll("button")].map((b) => b.textContent);
const button = (t: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === t)!;
const field = () => el.querySelector<HTMLInputElement>("#approveCode");
const type = (v: string) =>
  act(async () => {
    const f = field()!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(f, v);
    f.dispatchEvent(new Event("input", { bubbles: true }));
  });
const submit = () => act(async () => button("Rename").click());

describe("Approve", () => {
  it("asks a device with a passkey for it first, the code a link before the action", async () => {
    await show();
    expect(field()).toBeNull();
    expect(buttons()).toEqual(["Cancel", "Use the code instead", "Rename"]);
    expect(button("Rename").disabled).toBe(false);
    await submit();
    expect(approvals).toEqual(["passkey"]);
    expect(done).toHaveLength(1);
  });

  it("asks a device with no passkey for the code", async () => {
    hasPasskey = false;
    await show();
    expect(field()).not.toBeNull();
    expect(buttons()).toEqual(["Cancel", "Rename"]);
    expect(button("Rename").disabled).toBe(true);
    await type("123456");
    await submit();
    expect(approvals).toEqual([{ totp: "123456" }]);
    expect(done).toHaveLength(1);
  });

  it("turns to the code when the passkey is cancelled, and the code approves the same change", async () => {
    answer = async (how) => {
      if (how === "passkey") throw new DOMException("cancelled", "NotAllowedError");
      return { approved: { hash: "h", summary: "rename", method: "totp" }, approval: how };
    };
    await show();
    await submit();
    expect(el.querySelector(".err")?.textContent).toBe("The passkey was cancelled, or it timed out.");
    expect(field()).not.toBeNull();
    expect(document.activeElement).toBe(field());
    expect(buttons()).toEqual(["Cancel", "Use the passkey", "Rename"]);
    expect(done).toHaveLength(0);
    await type("654321");
    await submit();
    expect(approvals).toEqual(["passkey", { totp: "654321" }]);
    expect(proposed).toBe(1);
    expect(done).toHaveLength(1);
  });

  it("turns to the code when the host refuses the passkey", async () => {
    answer = async () => {
      throw new SysError(401, "passkey: bad signature");
    };
    await show();
    await submit();
    expect(field()).not.toBeNull();
  });

  it("hands its gate to the approval (a join's: the new device has not cancelled), and none when it has none", async () => {
    const gate = async () => async () => {};
    await act(async () => {
      root.render(<Approve ask={{ op: "rename", name: "x" }} action="Rename" gate={gate} onDone={(r) => void done.push(r)} autoFocus={false} />);
    });
    await submit();
    await show();
    await submit();
    expect(gates).toEqual([gate, undefined]);
  });

  it("stays on the passkey when the host is off: that is no passkey's fault", async () => {
    answer = async () => {
      throw new SysError(503, "no host is on");
    };
    await show();
    await submit();
    expect(field()).toBeNull();
    expect(el.querySelector(".err")?.textContent).toBe("no host is on");
  });
});
