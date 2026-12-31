// A relay's /relay/pair in memory, for tests (the real one:
// internal/relay/pair.go): nameplates (allocate, claim), slots (wait,
// allocate for), the pump between two ends, and a dead slot refused. Each
// message is delivered in a later microtask, in order, as a socket would.

const used = "this code was used: show a new one on the other device";
const expiredWords = "this code expired: show a new one on the other device";

export class FakeRelay {
  private next = 7;
  private plates = new Map<number, FakeWS>();
  /** A slot's waiter, or null once it is dead. */
  slots = new Map<string, FakeWS | null>();
  private peer = new Map<FakeWS, FakeWS>();
  /** Every control message sent to the relay, in order. */
  said: any[] = [];
  readonly WS: typeof WebSocket;

  constructor() {
    const relay = this;
    this.WS = class extends FakeWS {
      constructor(url: string) {
        super(relay, url);
      }
    } as unknown as typeof WebSocket;
  }

  /** The slot's expiry: its waiter hears expired, the slot is dead. */
  expire(slot: string) {
    const w = this.slots.get(slot);
    this.slots.set(slot, null);
    if (w) {
      w.deliver(JSON.stringify({ t: "expired" }));
      w.close();
    }
  }

  /** The waiter's connection is lost (the relay cut it). */
  drop(slot: string) {
    const w = this.slots.get(slot);
    this.slots.set(slot, null);
    w?.close();
  }

  handle(ws: FakeWS, data: unknown) {
    const other = this.peer.get(ws);
    if (typeof data !== "string") {
      if (other) other.deliver(new Uint8Array(data as Uint8Array).buffer);
      return;
    }
    const m = JSON.parse(data);
    this.said.push(m);
    const send = (v: unknown) => ws.deliver(JSON.stringify(v));
    const pair = (a: FakeWS, b: FakeWS) => {
      this.peer.set(a, b);
      this.peer.set(b, a);
      a.deliver(JSON.stringify({ t: "peer" }));
      b.deliver(JSON.stringify({ t: "peer" }));
    };
    if (m.t === "challenge") return send({ t: "challenge", nonce: btoa(String.fromCharCode(...new Uint8Array(32))) });
    if (m.t === "allocate" && m.for !== undefined) {
      if (!this.slots.has(m.for)) return send({ t: "error", error: expiredWords });
      const w = this.slots.get(m.for);
      if (!w || this.peer.has(w)) return send({ t: "error", error: w ? used : expiredWords });
      return pair(w, ws);
    }
    if (m.t === "allocate") {
      const n = this.next++;
      this.plates.set(n, ws);
      return send({ t: "nameplate", n, expires: Date.now() + 5 * 60_000 });
    }
    if (m.t === "claim") {
      const is = this.plates.get(m.n);
      this.plates.delete(m.n);
      if (!is) return send({ t: "error", error: "no such code: it was used, it expired, or it is mistyped" });
      return pair(is, ws);
    }
    if (m.t === "wait") {
      if (this.slots.has(m.slot)) return send({ t: "error", error: used });
      this.slots.set(m.slot, ws);
      return send({ t: "waiting", expires: Date.now() + 5 * 60_000 });
    }
  }

  gone(ws: FakeWS) {
    for (const [id, w] of this.slots) if (w === ws) this.slots.set(id, null);
    const other = this.peer.get(ws);
    this.peer.delete(ws);
    if (other) {
      this.peer.delete(other);
      queueMicrotask(() => other.close()); // after what ws sent before it closed (the pump ends)
    }
  }
}

class FakeWS extends EventTarget {
  readyState = 0;
  binaryType = "blob";
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(
    private relay: FakeRelay,
    readonly url: string,
  ) {
    super();
    queueMicrotask(() => {
      if (this.readyState !== 0) return;
      this.readyState = 1;
      this.dispatchEvent(new Event("open"));
    });
  }
  send(data: unknown) {
    if (this.readyState !== 1) return;
    const d = typeof data === "string" ? data : new Uint8Array(data as ArrayBuffer).slice();
    queueMicrotask(() => this.relay.handle(this, d));
  }
  deliver(data: unknown) {
    queueMicrotask(() => this.readyState > 0 && this.readyState < 3 && this.onmessage?.({ data }));
  }
  close() {
    if (this.readyState >= 2) return;
    this.readyState = 2;
    queueMicrotask(() => {
      this.readyState = 3;
      this.relay.gone(this);
      this.onclose?.();
      this.dispatchEvent(new Event("close"));
    });
  }
}
