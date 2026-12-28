// @vitest-environment happy-dom
// The subscriptions and the ACP fallback (model/live.ts, gql/ws.ts;
// docs/dun-acp.md "The subscriptions"): a host whose path serves /api/ is
// subscribed after its model is read; with both streams live and the
// model's sidebar the connections stop asking for the pushes; a stream
// that ends asks again and reads the model from its seq; deltas apply
// once by seq and trust events once, whichever path brought them.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetGql } from "../gql/client";
import { gatModel } from "../gql/testgat";
import { PING_MS, PROTOCOL } from "../gql/ws";
import { liveHooks, liveRetry, onTrust, resetLive, trustNote, wantsPushes } from "./live";
import { modelOf, onModelNote, readModel, resetModels, type Answer, type Rec } from "./store";

const H = "laptop";

/** The gateway's side of a graphql-transport-ws socket, driven by the test. */
class FakeWS {
  static all: FakeWS[] = [];
  static CONNECTING = 0;
  static OPEN = 1;
  readyState = 0;
  onopen: any;
  onclose: any;
  onmessage: any;
  sent: any[] = [];
  constructor(
    public url: string,
    public protocols?: string | string[],
  ) {
    FakeWS.all.push(this);
  }
  addEventListener() {}
  send(s: string) {
    this.sent.push(JSON.parse(s));
  }
  close() {
    if (this.readyState === 3) return;
    this.readyState = 3;
    this.onclose?.();
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  say(m: object) {
    this.onmessage?.({ data: JSON.stringify(m) });
  }
  /** The subscribe frames sent, by the operation's name. */
  sub(name: string): any {
    return this.sent.find((m) => m.type === "subscribe" && m.payload.query.includes(name));
  }
  /** Opens, acknowledges, and answers each stream's first message. */
  ready(first: Answer, sidebar = true) {
    this.open();
    expect(this.sent[0]).toEqual({ type: "connection_init", payload: {} });
    this.say({ type: "connection_ack" });
    this.model({ ...first, sidebar });
    this.trust({ host: H, snapshot: { linked: false }, event: null });
  }
  model(a: Answer & { reset?: boolean }) {
    const id = this.sub("dun_v1_modelDeltas").id;
    this.say({ id, type: "next", payload: { data: { dun_v1_modelDeltas: { ...gatModel(a), sidebar: a.sidebar ?? null, reset: a.reset ?? null, setup: null } } } });
  }
  trust(t: any) {
    const id = this.sub("dun_v1_trustEvents").id;
    this.say({ id, type: "next", payload: { data: { dun_v1_trustEvents: t } } });
  }
}

const rec = (id: string): Rec => ({ id, type: "chat", version: 1, owner: { kind: "person", id: "you" }, by: { kind: "agent", id }, at: "2026-12-27T10:00:00Z", body: { title: id } });

/** fetch: the query model at /h/laptop/api/graphql answered by answer (its POST's body given). */
function modelFetch(answer: (vars: any) => Answer | number) {
  const calls: any[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ url, body });
      const a = answer(body?.variables ?? {});
      if (typeof a === "number") return new Response("no", { status: a });
      return new Response(JSON.stringify({ data: { dun: { v1: { model: { ...gatModel(a), sidebar: a.sidebar ?? null } } } } }), { status: 200 });
    }),
  );
  return calls;
}

/** Lets the promises queued now run. */
const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

let asked: boolean[];

beforeEach(() => {
  vi.useFakeTimers();
  FakeWS.all = [];
  vi.stubGlobal("WebSocket", FakeWS);
  asked = [];
  liveHooks({ pushes: async (host, p) => void (host === H && asked.push(p)), setup: () => {} });
});

afterEach(() => {
  resetLive();
  resetModels();
  resetGql();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const snap: Answer = { epoch: "e1", seq: 1, snapshot: true, records: [rec("a")], sidebar: true };

describe("the subscriptions", () => {
  it("subscribe after the model is read; both live and sidebar: the pushes are not asked; one ending: asked again, the model read from its seq, no delta lost or doubled", async () => {
    const calls = modelFetch((v) => (v.since === undefined ? snap : { epoch: "e1", seq: 4, deltas: [{ seq: 4, put: rec("d") }], sidebar: true }));
    await readModel(H);
    expect(FakeWS.all).toHaveLength(1);
    const ws = FakeWS.all[0];
    expect(ws.url).toMatch(/\/h\/laptop\/api\/graphql$/);
    expect(ws.url.startsWith("ws")).toBe(true);
    expect(ws.protocols).toBe(PROTOCOL);
    expect(wantsPushes(H)).toBe(true);

    ws.ready({ epoch: "e1", seq: 2, deltas: [{ seq: 2, put: rec("b") }] });
    expect(ws.sub("dun_v1_modelDeltas").payload.variables).toEqual({ since: "1", epoch: "e1" });
    await settle();
    expect(wantsPushes(H)).toBe(false);
    expect(asked).toEqual([false]);
    expect(modelOf(H)!.seq).toBe(2);

    // While switching, a delta comes on both paths: applied once.
    onModelNote(H, { epoch: "e1", seq: 2, deltas: [{ seq: 2, put: rec("b") }], sidebar: true });
    onModelNote(H, { epoch: "e1", seq: 3, deltas: [{ seq: 3, put: rec("c") }], sidebar: true });
    ws.model({ epoch: "e1", seq: 3, deltas: [{ seq: 3, put: rec("c") }] });
    expect(modelOf(H)!.seq).toBe(3);
    expect([...modelOf(H)!.recs.keys()].sort()).toEqual(["a", "b", "c"]);

    // The stream fails mid-run: the pushes again, then the model from seq 3.
    let told = 0;
    onTrust(H, () => told++);
    ws.say({ id: ws.sub("dun_v1_modelDeltas").id, type: "error", payload: [{ message: "gone" }] });
    expect(wantsPushes(H)).toBe(true);
    await settle();
    expect(asked).toEqual([false, true]);
    expect(calls.at(-1).body.variables).toEqual({ since: "3", epoch: "e1" });
    await settle();
    expect(modelOf(H)!.seq).toBe(4);
    expect([...modelOf(H)!.recs.keys()].sort()).toEqual(["a", "b", "c", "d"]);
    expect(told).toBe(1);

    // One resubscribe at once, from the seq the desk had when it went (3,
    // beside the read): its first message repeats seq 4, applied once; it
    // works, so the pushes go again.
    expect(FakeWS.all).toHaveLength(2);
    const again = FakeWS.all[1];
    again.ready({ epoch: "e1", seq: 4, deltas: [{ seq: 4, put: rec("d") }] });
    expect(again.sub("dun_v1_modelDeltas").payload.variables).toEqual({ since: "3", epoch: "e1" });
    expect(modelOf(H)!.seq).toBe(4);
    await settle();
    expect(asked).toEqual([false, true, false]);
  });

  it("a resubscribe that fails too waits for an event: an ACP connection opening, setup ending, a wake", async () => {
    modelFetch(() => snap);
    await readModel(H);
    FakeWS.all[0].ready({ epoch: "e1", seq: 1 });
    await settle();
    FakeWS.all[0].close();
    await settle();
    expect(FakeWS.all).toHaveLength(2);
    FakeWS.all[1].close(); // the resubscribe at once: refused
    await settle();
    expect(FakeWS.all).toHaveLength(2);
    expect(wantsPushes(H)).toBe(true);
    vi.advanceTimersByTime(10 * PING_MS);
    expect(FakeWS.all).toHaveLength(2); // no timer brings it back
    liveRetry(H);
    expect(FakeWS.all).toHaveLength(3);
  });

  it("a silent socket is closed at the next ping: no pong, the pushes again", async () => {
    modelFetch(() => snap);
    await readModel(H);
    const ws = FakeWS.all[0];
    ws.ready({ epoch: "e1", seq: 1 });
    await settle();
    expect(wantsPushes(H)).toBe(false);
    vi.advanceTimersByTime(PING_MS);
    expect(ws.sent.at(-1)).toEqual({ type: "ping" });
    ws.say({ type: "pong" });
    vi.advanceTimersByTime(PING_MS); // answered: pinged again
    expect(ws.readyState).toBe(1);
    vi.advanceTimersByTime(PING_MS); // not answered: dead
    expect(ws.readyState).toBe(3);
    expect(wantsPushes(H)).toBe(true);
  });

  it("a socket inside a host's tunnel is not closed for a late pong: a slow host keeps its subscriptions", async () => {
    class TunnelWS extends FakeWS {
      readonly tunneled = true;
    }
    vi.stubGlobal("WebSocket", TunnelWS);
    modelFetch(() => snap);
    await readModel(H);
    const ws = FakeWS.all[0];
    ws.ready({ epoch: "e1", seq: 1 });
    await settle();
    vi.advanceTimersByTime(5 * PING_MS); // nothing heard: the tunnel is the judge
    expect(ws.readyState).toBe(1);
    expect(FakeWS.all).toHaveLength(1);
    expect(wantsPushes(H)).toBe(false);
  });

  it("a dund restart on the stream (a reset) reads a snapshot", async () => {
    const calls = modelFetch((v) => (v.since === undefined ? { ...snap, epoch: v.epoch ? "e1" : "e2", seq: 9 } : snap));
    await readModel(H);
    const ws = FakeWS.all[0];
    ws.ready({ epoch: "e1", seq: 1 });
    ws.model({ epoch: "e2", seq: 9, reset: true });
    await settle();
    expect(calls.at(-1).body.variables).toEqual({});
    expect(modelOf(H)!.epoch).toBe("e2");
  });

  it("without sidebar (an older dund) the pushes stay asked: _dunacp/sessions is still needed", async () => {
    modelFetch(() => ({ ...snap, sidebar: undefined }));
    await readModel(H);
    FakeWS.all[0].ready({ epoch: "e1", seq: 1 }, false);
    await settle();
    expect(wantsPushes(H)).toBe(true);
    expect(asked).toEqual([]);
  });

  it("an older gateway on the path (404): no socket, the pushes asked", async () => {
    modelFetch(() => 404);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => (url.includes("api/graphql") ? new Response("", { status: 404 }) : new Response(JSON.stringify(snap), { status: 200 }))),
    );
    await readModel(H);
    expect(modelOf(H)!.seq).toBe(1);
    expect(FakeWS.all).toHaveLength(0);
    expect(wantsPushes(H)).toBe(true);
    liveRetry(H);
    expect(FakeWS.all).toHaveLength(0);
  });

  it("refused (setup mode: an error frame): the pushes stay asked", async () => {
    modelFetch(() => snap);
    await readModel(H);
    const ws = FakeWS.all[0];
    ws.open();
    ws.say({ type: "connection_ack" });
    ws.say({ id: ws.sub("dun_v1_modelDeltas").id, type: "error", payload: [{ message: "setup mode" }] });
    await settle();
    expect(wantsPushes(H)).toBe(true);
    expect(asked).toEqual([]);
  });
});

describe("trust events", () => {
  it("are told once, from the stream or from ACP's _dunacp/trust", async () => {
    modelFetch(() => snap);
    await readModel(H);
    const ws = FakeWS.all[0];
    ws.ready({ epoch: "e1", seq: 1 });
    let told = 0;
    onTrust(H, () => told++);
    const at = "2026-12-27T10:00:00.123456789Z";
    ws.trust({ host: H, snapshot: null, event: { kind: "approved", at, ceremony: "c1", sub: null, name: null, keyId: "k", request: "r1", detail: null } });
    trustNote(H, { kind: "approved", at, ceremony: "c1", key_id: "k", request: "r1" }); // the same event on ACP
    expect(told).toBe(1);
    trustNote(H, { kind: "approved", at, ceremony: "c2", key_id: "k", request: "r2" });
    expect(told).toBe(2);
  });
});
