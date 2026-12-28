// @vitest-environment happy-dom
// A host's Security window (tiles/HostSecurity.tsx, tiles/hostsec.ts):
// which user it runs as and how isolated, its folders with Remove and Add
// folder (each a trust run: asked, approved in the system at that host,
// signed by this device), its sandbox, its privileged changes, what its
// user holds, and the sandbox seam; your own user labelled less isolated.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: [string, any][] = [];
let gets: string[] = [];
let trust: any;
let approveProps: any;
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (init?.method === "POST") posts.push([path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    if (path === "/h/box/host/trust" || path.startsWith("/h/box/host/trust?")) {
      gets.push(path);
      return json(trust);
    }
    if (path === "/h/box/host") return json({ host: "box", hidden: [], turns: 0, mcp: [{ id: "github", transport: "http", auth: "ok" }, { id: "bash", transport: "stdio" }], providers: [{ name: "anthropic" }] });
    if (path === "/h/box/host/trust/ask") {
      if (body.arg.includes(".ssh")) return new Response("folder-grant.sh: /home/c/.ssh is a secret folder", { status: 400 });
      return json(pendingRun(body.step === "grant" ? `Grant dun ${body.arg}` : `Take ${body.arg} back from dun`));
    }
    if (path === "/h/box/host/trust/approve" && body.fingerprint !== "K7Q2AB") return new Response("the code doesn't match this request", { status: 409 });
    if (path === "/h/box/host/trust/deny" || path === "/h/box/host/trust/approve") return json({ ...pendingRun("x"), state: path.endsWith("deny") ? "rejected" : "approved" });
    return new Response("not here", { status: 404 });
  },
}));
vi.mock("../relay/Approve", () => ({
  Approve: (p: any) => {
    approveProps = p;
    return (
      <div className="approve">
        {p.children}
        <button onClick={p.onCancel}>{p.cancelLabel}</button>
        <button className="primary" onClick={() => p.onDone({})}>
          {p.action}
        </button>
      </div>
    );
  },
}));
vi.mock("../relay/app", async (orig) => ({
  ...(await orig<any>()),
  deviceKeys: async () => ({ sign: { pub: new Uint8Array(32).fill(7) } }),
  deviceSign: async (m: Uint8Array) => ({ pub: "devpub", sig: new Uint8Array(64).fill(m.length % 256) }),
  hostByLabel: () => ({ ref: { mailbox: "mbox-box" } }),
  keypartHistory: async () => kpAnswer,
  keypartAt: (mb: string) => ({ at: mb }),
}));
let kpAnswer: any = { history: [], primary: true, host: "mbox-box" };
let flowCalls: any[] = [];
vi.mock("../relay/keypartflow", () => ({
  setUpSplit: async (deps: any, primary: string) => {
    flowCalls.push(["setup", deps.at, primary]);
    return { keyId: "ed25519:0011223344556677", minisign: "00AA", part3: "trust-part-v1.part3text" };
  },
  approveWithSplit: async (deps: any, id: string, draft: any, ask: any, deliver: (s: string) => Promise<any>) => {
    flowCalls.push(["approve", deps.at, id, draft.key, ask.subject]);
    return deliver("c2ln");
  },
}));

const store = await import("../store");
const { HostSecurity } = await import("./HostSecurity");
const { approvalAsk, deliverSigned, isolationLine, keypartLines, runDetail, runWords, signedBytes, signedWords } = await import("./hostsec");
const { fromB64 } = await import("../relay/bytes");

const canon = btoa("{\"grant\":1}");
function pendingRun(summary: string) {
  return { id: "r1", state: "pending", script: "folder-grant.sh", sha256: "ab".repeat(32), args: [], summary, fingerprint: "K7Q2AB", fresh: "code+fingerprint", created: new Date().toISOString(), draft: { key: "k", domain: "trust-grant-v1\n", canon, sha256: "cd".repeat(32) } };
}
const separate = () => ({
  isolation: { user: "dun", separate: true, person: "c", folders: 1 },
  linked: true,
  hostKey: true,
  host: "box",
  unit: "dun-acp",
  subject: "trust.0123456789abcdef",
  steps: ["grant", "revoke", "restart", "remove-service", "remove-user"],
  scripts: [{ name: "folder-grant.sh", sha256: "ab".repeat(32), run: true }],
  machine: { folders: ["/home/c/src/dun"], hardening: ["User=dun", "NoNewPrivileges=yes", "ProtectSystem=strict"], installed: true },
  runs: [{ id: "r0", state: "ok", script: "folder-grant.sh", sha256: "ab".repeat(32), host: "box", runAs: "root", args: [], summary: "Grant dun /home/c/src/dun", created: new Date(Date.now() - 3 * 3600_000).toISOString(), result: { exit_code: 0 } }],
  signed: [
    { id: "s1", kind: "sign", state: "approved", product: "dun", file: "dun-1.0.0.tar.gz", prehash: "cd".repeat(64), keyId: "ed25519:dun", signature: "c2ln", created: new Date(Date.now() - 3 * 3600_000).toISOString(), decided: new Date(Date.now() - 3 * 3600_000).toISOString() },
    { id: "s2", kind: "sign", state: "approved", product: "dun", version: "v1.2.3", prehash: "cd".repeat(64), keyId: "ed25519:dun", signature: "c2ln", created: new Date(Date.now() - 3600_000).toISOString(), decided: new Date(Date.now() - 3600_000).toISOString() },
    { id: "s3", kind: "grant", state: "approved", diff: [{ dimension: "net.domains", kind: "subset", ask: "example.com" }], granted: [{ dimension: "net.domains", kind: "subset", ask: "example.com", approved: "example.com" }], expiry: 3600e9, created: new Date(Date.now() - 60_000).toISOString(), decided: new Date(Date.now() - 60_000).toISOString() },
  ],
  sandboxes: {
    sandboxes: ["open", "loose", "balanced", "secure", "paranoid"].map((name) => ({ name, revision: "v0.51", hash: name + "-hash" })),
    minimum: { system: { name: "balanced", revision: "v0.51", hash: "balanced-hash" }, host: { name: "secure", revision: "v0.51", hash: "secure-hash" } },
    effective: { name: "secure", revision: "v0.51", hash: "secure-hash" },
    default: { system: { name: "", revision: "", hash: "" }, host: { name: "loose", revision: "v0.51", hash: "loose-hash" } },
    start: { name: "secure", revision: "v0.51", hash: "secure-hash" },
    subjects: { system: "sandbox.minimum", host: "sandbox.minimum.0123456789abcdef", loosen: "sandbox.loosen.0123456789abcdef", systemDefault: "sandbox.default", hostDefault: "sandbox.default.0123456789abcdef" },
    system: true,
    sessions: [{ agent: "dun", session: "s1", title: "fix the parser", sandbox: "open", below: true, by: "laptop", method: "passkey" }],
  },
});

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => {});
};
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const sec = (name: string) => el.querySelector(`section[aria-label="${name}"]`) as HTMLElement;
const open = async (name: string) => {
  await act(async () => (sec(name).querySelector(".hwHd") as HTMLButtonElement).click());
};
const show = async () => {
  await act(async () => root.render(<HostSecurity host="box" />));
  await flush();
};

beforeEach(() => {
  kpAnswer = { history: [], primary: true, host: "mbox-box" };
  flowCalls = [];
  posts = [];
  gets = [];
  approveProps = null;
  trust = separate();
  store.set({ host: "box", hosts: [{ name: "box", reachable: true, agents: [] } as any], sessions: {}, wins: {}, phone: false, conns: {} });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a host's Security window", () => {
  it("says it runs as a separate user and what reaches what; nothing but its folders open by itself", async () => {
    await show();
    expect(el.querySelector(".hwHead .hwM")!.textContent).toBe("runs as dun, a separate user");
    expect(el.querySelector(".hwNote")!.textContent).toContain("only the folders granted to dun");
    expect([...sec("Can reach").querySelectorAll(".hwT")].map((t) => t.textContent)).toEqual(["/home/c/src/dun"]);
    for (const s of ["Sandbox", "Privileged changes", "Signed items", "Held by dun", "Trust"]) expect(sec(s).querySelector("ul")).toBeNull();
    await open("Sandbox");
    expect(sec("Sandbox").textContent).toContain("NoNewPrivileges=yes");
    expect(sec("Sandbox").textContent).not.toContain("User=dun");
    await open("Privileged changes");
    expect(sec("Privileged changes").textContent).toContain("Grant dun /home/c/src/dun");
    expect(sec("Privileged changes").textContent).toContain("done · 3 h ago");
    // The run's host, run user, script sha and result ride the row.
    expect(sec("Privileged changes").textContent).toContain("box as root");
    expect(sec("Privileged changes").textContent).toContain("abababab");
    expect(sec("Privileged changes").textContent).toContain("exit 0");
    await open("Signed items");
    const signed = sec("Signed items").textContent!;
    expect(signed).toContain("dun dun-1.0.0.tar.gz cdcdcdcd · signed · 3 h ago");
    expect(signed).toContain("dun v1.2.3 · signed · 1 h ago");
    expect(signed).toContain("net.domains · 1 h · signed · 1 min ago");
    expect(signed).toContain("product");
    expect(signed).toContain("release");
    expect(signed).toContain("grant");
    await open("Held by dun");
    expect(sec("Held by dun").textContent).toContain("github MCP login");
    expect(sec("Held by dun").textContent).not.toContain("bash");
    expect(sec("Held by dun").textContent).toContain("anthropic provider key");
    expect(sec("Held by dun").textContent).toContain("do not carry over");
    await open("Trust");
    expect(sec("Trust").textContent).toContain("folder-grant.sh abababababab");
    expect(sec("Trust").textContent).toContain("Remove the helper");
    expect(sec("Trust").textContent).toContain("No split key: each device signs root runs with its own key");
    expect(sec("Trust").textContent).toContain("A run here is given no secret");
  });

  it("says none yet for a host with no runs and no signed items", async () => {
    trust = { ...separate(), runs: [], signed: [] };
    await show();
    await open("Privileged changes");
    expect(sec("Privileged changes").textContent).toContain("None yet.");
    await open("Signed items");
    expect(sec("Signed items").textContent).toContain("None yet.");
  });

  it("lists the sandboxes, the minimum and the sessions below it with who confirmed them; a minimum is set as an approved system change", async () => {
    await show();
    expect(sec("Sandboxes").querySelector("ul")).toBeNull(); // nothing opens by itself
    await open("Sandboxes");
    const t = sec("Sandboxes").textContent!;
    expect(t).toContain("minimum secure · the system's balanced · box's secure");
    expect(t).toContain("open · loose · balanced · secure · paranoid");
    expect(t).toContain("fix the parser");
    expect(t).toContain("open · below the minimum · confirmed by laptop (passkey)");
    expect(t).toContain("Not enforced yet");
    await act(async () => button("Set the minimum…")!.click());
    const sel = sec("Sandboxes").querySelector('select[aria-label="Minimum sandbox"]') as HTMLSelectElement;
    await act(async () => {
      sel.value = "paranoid";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(approveProps.at).toBe("mbox-box");
    const ask = await approveProps.ask();
    expect(ask.subject).toBe("sandbox.minimum.0123456789abcdef");
    expect(JSON.parse(atob(ask.value))).toEqual({ name: "paranoid", revision: "v0.51", hash: "paranoid-hash" });
    const bs = [...sec("Sandboxes").querySelectorAll(".approve button")].map((b) => b.textContent);
    expect(bs[bs.length - 1]).toBe("Set it"); // the action on the right
  });

  it("shows the default beside the minimum, says when it is below it, and sets it as an approved system change", async () => {
    await show();
    await open("Sandboxes");
    const t = sec("Sandboxes").textContent!;
    expect(t).toContain("default secure · the system's none · box's loose");
    expect(t).toContain("Below this host's minimum (secure): new sessions start at secure.");
    expect(t).toContain("Not enforced yet");
    await act(async () => button("Set the default…")!.click());
    const sel = sec("Sandboxes").querySelector('select[aria-label="Default sandbox"]') as HTMLSelectElement;
    await act(async () => {
      sel.value = "paranoid";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(sec("Sandboxes").textContent).toContain("A pick looser than the default, at or above the minimum, asks nothing.");
    const ask = await approveProps.ask();
    expect(ask.op).toBe("set");
    expect(ask.subject).toBe("sandbox.default.0123456789abcdef");
    expect(JSON.parse(atob(ask.value))).toEqual({ name: "paranoid", revision: "v0.51", hash: "paranoid-hash" });
    const bs = [...sec("Sandboxes").querySelectorAll(".approve button")].map((b) => b.textContent);
    expect(bs[bs.length - 1]).toBe("Set it");
  });

  it("asks for a folder, says a refusal, and approves a pending run at that host: the system's approval, then this device's signature", async () => {
    await show();
    await act(async () => button("Add folder")!.click());
    const bs = [...sec("Can reach").querySelectorAll("form button")].map((b) => b.textContent);
    expect(bs).toEqual(["Cancel", "Ask"]); // the action on the right
    const input = el.querySelector("#hsFolder") as HTMLInputElement;
    const type = async (v: string) => {
      await act(async () => {
        const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
        set.call(input, v);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
    };
    await type("/home/c/.ssh");
    await act(async () => button("Ask")!.click());
    await flush();
    expect(sec("Can reach").textContent).toContain("is a secret folder");
    await type("/home/c/src/aw4");
    trust.runs = [pendingRun("Grant dun /home/c/src/aw4"), ...trust.runs];
    await act(async () => button("Ask")!.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/host/trust/ask", { step: "grant", arg: "/home/c/src/aw4" }]);
    expect(approveProps.at).toBe("mbox-box");
    expect(approveProps.ask).toEqual({ op: "set", subject: "trust.0123456789abcdef", value: btoa(JSON.stringify({ request: "r1", grant: "cd".repeat(32), step: "folder-grant.sh", summary: "Grant dun /home/c/src/aw4" })) });
    expect(el.querySelector('[aria-label="A privileged change waits"]')!.textContent).toContain("Grant dun /home/c/src/aw4");
    expect([...el.querySelectorAll(".approve button")].map((b) => b.textContent)).toEqual(["Refuse", "Approve"]);
    expect(button("Remove")!.disabled).toBe(true); // one run at a time
    await act(async () => button("Approve")!.click());
    await flush();
    const sent = posts.find((p) => p[0] === "/h/box/host/trust/approve")![1];
    expect(sent.id).toBe("r1");
    expect(sent.fingerprint).toBe("K7Q2AB"); // as the window showed it
    expect(sent.device).toBe("devpub"); // the key the draft names: this device's
    expect(gets.at(-1)).toBe(`/h/box/host/trust?device=${encodeURIComponent(btoa(String.fromCharCode(...new Uint8Array(32).fill(7))))}`);
    expect(sent.canon).toBe(canon);
    expect(fromB64(sent.sig)[0]).toBe(("trust-grant-v1\n".length + fromB64(canon).length) % 256);
  });

  it("refuses a pending run and takes a folder back", async () => {
    trust.runs = [pendingRun("Grant dun /home/c/x")];
    await show();
    trust.runs = [];
    await act(async () => button("Refuse")!.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/host/trust/deny", { id: "r1", reason: "refused in the desk" }]);
    expect(el.querySelector('[aria-label="A privileged change waits"]')).toBeNull();
    await act(async () => button("Remove")!.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/host/trust/ask", { step: "revoke", arg: "/home/c/src/dun" }]);
  });

  it("says when root runs are the split key's", async () => {
    trust = { ...separate(), split: "ed25519:0011223344556677" };
    await show();
    await open("Trust");
    expect(sec("Trust").textContent).toContain("signed by the split key ed25519:0011223344556677");
  });

  it("sets the split key up here in one tap, then offers part 3 to keep off this device", async () => {
    await show();
    await open("Trust");
    await act(async () => button("Set up the split key…")!.click());
    const f = el.querySelector('[aria-label="Set up the split key"]')!;
    expect(f.textContent).toContain("part 1 stays on this host, part 2 on this device under your passkey, part 3 is your backup");
    expect([...f.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Cancel", "Split"]); // the action on the right
    await act(async () => button("Split")!.click());
    await flush();
    expect(flowCalls).toEqual([["setup", "mbox-box", "mbox-box"]]);
    const p3 = el.querySelector('[aria-label="Part 3"]')!;
    expect((p3.querySelector("textarea") as HTMLTextAreaElement).value).toBe("trust-part-v1.part3text");
    expect(p3.textContent).toContain("keep it off this device, in a password manager, or download it");
    expect([...p3.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Done", "Download part 3"]);
  });

  it("with a split key elsewhere, shows the re-link that moves root runs to it, and no setup", async () => {
    kpAnswer = { history: [], primary: false, host: "mbox-box", split: { host: "mbox-pi", key_id: "ed25519:aa", group: "" } };
    await show();
    await open("Trust");
    expect(sec("Trust").textContent).toContain("The system's split key is ed25519:aa");
    expect(sec("Trust").textContent).toContain("trust-setup.sh --link-only --person c --user dun");
    expect(button("Set up the split key…")).toBeUndefined();
  });

  it("approves a split-key run with one tap at the primary and delivers the signature here", async () => {
    kpAnswer = { history: [], primary: false, host: "mbox-box", split: { host: "mbox-pi", key_id: "ed25519:aa", group: "" } };
    const r = pendingRun("Grant dun /home/c/x") as any;
    r.draft.split = true;
    r.draft.key = "ed25519:aa";
    trust.runs = [r];
    await show();
    const w = el.querySelector('[aria-label="A privileged change waits"]')!;
    expect(w.textContent).toContain("One tap approves it and signs it with the split key");
    expect([...w.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Refuse", "Approve"]);
    await act(async () => button("Approve")!.click());
    await flush();
    expect(flowCalls).toEqual([["approve", "mbox-pi", "r1", "ed25519:aa", "trust.0123456789abcdef"]]);
    const sent = posts.find((p) => p[0] === "/h/box/host/trust/approve")![1];
    expect(sent).toEqual({ id: "r1", canon, sig: "c2ln", device: btoa(String.fromCharCode(...new Uint8Array(32).fill(7))), fingerprint: "K7Q2AB" });
    expect(w.querySelector('[aria-label="Request code"]')!.textContent).toBe("request code K7Q2AB");
  });

  describe("the request code (trust's fingerprint)", () => {
    beforeEach(() => vi.useFakeTimers());
    afterEach(() => vi.useRealTimers());

    it("shows it beside the run it approves and sends it back with the approve", async () => {
      trust.runs = [pendingRun("Grant dun /home/c/x")];
      await show();
      const w = el.querySelector('[aria-label="A privileged change waits"]')!;
      const head = w.querySelector("b")!.parentElement!;
      expect(head.textContent).toBe("Grant dun /home/c/x · request code K7Q2AB");
      await act(async () => button("Approve")!.click());
      await flush();
      const sent = posts.find((p) => p[0] === "/h/box/host/trust/approve")![1];
      expect(sent.fingerprint).toBe("K7Q2AB");
    });

    it("says it in plain words when the host refuses the code", async () => {
      const toasts: string[] = [];
      const spy = vi.spyOn(store, "toast").mockImplementation((m: string) => void toasts.push(m));
      try {
        trust.runs = [{ ...pendingRun("Grant dun /home/c/x"), fingerprint: "ZZZZZZ" }];
        await show();
        expect(el.querySelector('[aria-label="Request code"]')!.textContent).toBe("request code ZZZZZZ");
        await act(async () => button("Approve")!.click());
        await flush();
        expect(posts.find((p) => p[0] === "/h/box/host/trust/approve")![1].fingerprint).toBe("ZZZZZZ");
        expect(toasts).toEqual(["box: the code doesn't match this request"]);
      } finally {
        spy.mockRestore();
      }
    });

    it("sends none where the run's fresh does not ask for it, and shows none where it has none", async () => {
      trust.runs = [{ ...pendingRun("Grant dun /home/c/x"), fingerprint: undefined, fresh: "code" }];
      await show();
      expect(el.querySelector('[aria-label="Request code"]')).toBeNull();
      await act(async () => button("Approve")!.click());
      await flush();
      expect("fingerprint" in posts.find((p) => p[0] === "/h/box/host/trust/approve")![1]).toBe(false);
    });
  });

  it("labels your own user less isolated, and offers the separate user's setup", async () => {
    trust = { ...separate(), isolation: { user: "c", separate: false, folders: 0 }, linked: false, runs: [], scripts: [] };
    await show();
    expect(el.querySelector(".hwHead .hwM")!.textContent).toBe("runs as c, your own user · less isolated");
    expect(el.querySelector(".hwNote")!.textContent).toContain("can reach everything c can");
    expect(sec("Can reach")).toBeNull();
    // The in-place move is not offered yet: it does not stop the person's
    // own unit, so only the new host's setup is.
    expect(el.textContent).not.toContain("Move this host in place");
    expect(el.textContent).not.toContain("--move-home");
    await act(async () => button("Set up a separate user…")!.click());
    expect(Object.keys(store.get().wins)).toContain("newhost");
  });
});

describe("hostsec's words", () => {
  it("delivers a split signature once the host's log has the primary's approval (gossip)", async () => {
    const r = pendingRun("x") as any;
    let n = 0;
    const waits: number[] = [];
    const real = posts;
    const mod = await import("../net");
    const spy = vi.spyOn(mod, "gwFetch").mockImplementation(async (path: string, init?: RequestInit) => {
      n++;
      if (n <= 2) return new Response("the system has no approval of this run: approve it with your passkey or the code first", { status: 409 });
      real.push([path, JSON.parse(String(init!.body))]);
      return new Response(JSON.stringify({ ...r, state: "approved" }));
    });
    try {
      const got = await deliverSigned("box", r, "c2ln", "dev", async (ms) => void waits.push(ms));
      expect(got.state).toBe("approved");
      expect(waits).toEqual([1000, 2000]);
    } finally {
      spy.mockRestore();
    }
  });

  it("says the split key's History: approved, not signed, where a tap never signed", () => {
    const at = "2026-12-16T12:00:00Z";
    const lines = keypartLines([
      { at, kind: "ceremony.unlocked", ceremony: "c3", name: "phone" },
      { at, kind: "ceremony.failed", ceremony: "c3", detail: "the share does not verify" },
      { at, kind: "draft.signed", ceremony: "c2", name: "phone", request: "0123456789abcdef00" },
      { at, kind: "ceremony.unlocked", ceremony: "c2", name: "phone" },
      { at, kind: "ceremony.failed", ceremony: "c1", detail: "another run or grant" },
      { at, kind: "ceremony.begun", ceremony: "c1" },
      { at, kind: "key.reload_failed", detail: "pins lag" },
    ]).map((l) => l.words);
    expect(lines).toEqual([
      "approved, not signed by phone: the share does not verify",
      "signed run 0123456789ab by phone",
      "not approved: another run or grant",
      "trust did not take the split key: pins lag",
    ]);
  });

  it("says the host window's line and a run's state", () => {
    expect(isolationLine({ user: "dun", separate: true, folders: 1 })).toBe("runs as dun · 1 folder");
    expect(isolationLine({ user: "c", separate: false, folders: 0 })).toBe("runs as c, your user");
    expect(isolationLine(undefined)).toBe("");
    const r = pendingRun("x") as any;
    expect(runWords(r, Date.now())).toBe("waiting for your approval · just now");
    expect(runWords({ ...r, state: "failed", result: { exit_code: 2 } }, Date.now())).toBe("failed (exit 2) · just now");
    expect(runWords({ ...r, state: "error", result: { error: "trust exec: no grant" } }, Date.now())).toContain("failed: trust exec: no grant");
    expect(runDetail({ ...r, host: "box", runAs: "root", state: "ok", result: { exit_code: 0 } })).toBe("box as root · " + "ab".repeat(32).slice(0, 8) + " · exit 0");
    expect(runDetail(r)).toBe("abababab"); // no host, not finished: the script's sha alone
    const now = Date.now();
    expect(signedWords({ id: "s", kind: "sign", state: "approved", product: "dun", version: "v1.2.3", created: new Date(now - 3600_000).toISOString(), decided: new Date(now - 3600_000).toISOString() }, now)).toBe("dun v1.2.3 · signed · 1 h ago");
    expect(signedWords({ id: "s", kind: "grant", state: "pending", diff: [{ dimension: "net.domains", kind: "subset", ask: "example.com" }], expiry: 3600e9, created: new Date(now).toISOString() }, now)).toBe("net.domains · 1 h · waiting for your approval · just now");
  });

  it("signs the draft's domain, then its canonical bytes; approves the request and the grant's sha256", () => {
    const r = pendingRun("x") as any;
    expect(new TextDecoder().decode(signedBytes(r.draft))).toBe("trust-grant-v1\n{\"grant\":1}");
    expect(JSON.parse(atob(approvalAsk("trust.s", r).value!))).toEqual({ request: "r1", grant: "cd".repeat(32), step: "folder-grant.sh", summary: "x" });
  });
});
