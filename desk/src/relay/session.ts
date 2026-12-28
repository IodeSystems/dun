// The tunnel's resumable session and its streams, the desk's side of
// agentkit's securelink Session and internal/tunnel/mux.go (the same
// frames; vectors.json has encoded examples). A session outlives its transports: every data frame
// is numbered and kept until the host acknowledges it, and a new transport
// (a reconnect, with a new Noise handshake) gets what the host has not
// received sent again. Streams over the session carry the desk's HTTP calls
// and WebSockets.

import { bytes, concat, dec, readU32, readU64, u32, u64, utf8, type Bytes } from "./bytes";
import { MAX_MESSAGE } from "./noise";

export const FRAME_DATA = 1;
export const FRAME_ACK = 2;
export const FRAME_CLOSE = 3;
const FRAME_HEADER = 17;
/** The largest payload of one data frame (internal/tunnel.MaxData). */
export const MAX_DATA = MAX_MESSAGE - 16 - FRAME_HEADER;

export const OP_OPEN = 1;
export const OP_HEAD = 2;
export const OP_DATA = 3;
export const OP_END = 4;
export const OP_CLOSE = 5;
export const FLAG_BINARY = 1;
export const FLAG_FIN = 2;
const MUX_HEADER = 6;
/** The most body one stream frame carries (internal/tunnel.MaxChunk). */
export const MAX_CHUNK = MAX_DATA - MUX_HEADER;
/** A WebSocket message's bound, reassembled (the gateway's own). */
export const MAX_WS_MESSAGE = 32 << 20;

const ACK_AFTER_MS = 50;
const ACK_EVERY = 16;

export function encodeFrame(type: number, seq: number, ack: number, p: Uint8Array = bytes(0)): Bytes {
  return concat(Uint8Array.of(type), u64(seq), u64(ack), p);
}

export function encodeStreamFrame(op: number, id: number, flags: number, body: Uint8Array = bytes(0)): Bytes {
  return concat(Uint8Array.of(op), u32(id), Uint8Array.of(flags), body);
}

/** Where a session's frames go: the current transport. */
export interface Wire {
  send(frame: Bytes): void;
}

export class ProtocolError extends Error {}

export class Session {
  id = "";
  private next = 0; // the last seq sent
  recv = 0; // the last seq received in order
  private ackSent = 0;
  private unacked: { seq: number; data: Bytes; at: number }[] = [];
  private heardAt = 0; // when the host's last frame arrived (Date.now)
  private wire: Wire | null = null;
  private ackTimer: ReturnType<typeof setTimeout> | undefined;
  closed = false;
  onData: (p: Bytes) => void = () => {};
  onClose: (reason: string) => void = () => {};
  /** A frame now waits for the host's ack, none did before (the tunnel's slow watch starts). */
  onPending: () => void = () => {};

  /** Bytes sent and not yet acknowledged. */
  unackedBytes(): number {
    return this.unacked.reduce((n, f) => n + f.data.length, 0);
  }

  send(p: Uint8Array) {
    if (this.closed) throw new Error("the tunnel's session is closed");
    if (p.length > MAX_DATA) throw new Error("a frame too large");
    const seq = ++this.next;
    const data = new Uint8Array(p) as Bytes;
    this.unacked.push({ seq, data, at: Date.now() });
    if (this.unacked.length === 1) this.onPending();
    if (this.wire) {
      this.ackSent = this.recv;
      this.wire.send(encodeFrame(FRAME_DATA, seq, this.recv, data));
    }
  }

  /** A new transport: the host has received up to peerRecv; the rest goes again. */
  attach(wire: Wire, peerRecv: number) {
    if (this.closed) return;
    if (peerRecv > this.next) {
      this.close("the host acknowledged frames never sent");
      throw new ProtocolError("bad resume");
    }
    this.dropAcked(peerRecv);
    this.wire = wire;
    this.ackSent = this.recv;
    // An ack first, always (as securelink's Go side does): it proves this
    // side holds the new keys. A host whose old transport is still
    // half-open keeps it until the new one sends a valid frame (a replayed
    // handshake cannot), so a resume with nothing to resend would
    // otherwise wait up to 30 s.
    wire.send(encodeFrame(FRAME_ACK, 0, this.recv));
    for (const f of this.unacked) wire.send(encodeFrame(FRAME_DATA, f.seq, this.recv, f.data));
  }

  detach() {
    this.wire = null;
    clearTimeout(this.ackTimer);
    this.ackTimer = undefined;
  }

  get attached() {
    return this.wire !== null;
  }

  /**
   * How long the host has been silent on what this side sent: since the
   * oldest unacknowledged frame, or the host's last frame if later; 0 with
   * nothing unacknowledged. The host acks within 50 ms of a frame, before
   * any answer, so this is the link's delay, not the gateway's.
   */
  waiting(now: number): number {
    if (!this.unacked.length) return 0;
    return Math.max(0, now - Math.max(this.unacked[0].at, this.heardAt));
  }

  private dropAcked(ack: number) {
    let i = 0;
    while (i < this.unacked.length && this.unacked[i].seq <= ack) i++;
    if (i) this.unacked = this.unacked.slice(i);
  }

  /** A decrypted frame from the transport; a protocol error closes the session. */
  receive(b: Uint8Array) {
    if (this.closed) return;
    if (b.length < FRAME_HEADER) return this.fail();
    const type = b[0];
    const seq = readU64(b, 1);
    const ack = readU64(b, 9);
    if (ack > this.next) return this.fail();
    this.heardAt = Date.now();
    this.dropAcked(ack);
    if (type === FRAME_DATA) {
      if (seq === this.recv + 1) {
        this.recv = seq;
        this.scheduleAck();
        this.onData(b.subarray(FRAME_HEADER) as Bytes);
      } else if (seq > this.recv) return this.fail();
      else this.scheduleAck(); // sent again across a reconnect: had it
    } else if (type === FRAME_CLOSE) {
      this.close("the host closed the session: " + dec.decode(b.subarray(FRAME_HEADER)), false);
    } else if (type !== FRAME_ACK) return this.fail();
  }

  private fail() {
    this.close("tunnel protocol error");
  }

  private scheduleAck() {
    if (this.recv - this.ackSent >= ACK_EVERY) return this.sendAck();
    this.ackTimer ??= setTimeout(() => this.sendAck(), ACK_AFTER_MS);
  }

  private sendAck() {
    clearTimeout(this.ackTimer);
    this.ackTimer = undefined;
    if (!this.wire || this.closed || this.recv === this.ackSent) return;
    this.ackSent = this.recv;
    this.wire.send(encodeFrame(FRAME_ACK, 0, this.recv));
  }

  close(reason: string, tell = true) {
    if (this.closed) return;
    if (tell && this.wire) this.wire.send(encodeFrame(FRAME_CLOSE, 0, 0, utf8(reason.slice(0, 200))));
    this.closed = true;
    this.detach();
    this.unacked = [];
    this.onClose(reason);
  }
}

export interface OpenMsg {
  kind: "http" | "ws";
  method?: string;
  path: string;
  headers?: Record<string, string>;
  protocols?: string[];
}

export interface HeadMsg {
  status: number;
  headers?: Record<string, string>;
  protocol?: string;
}

/** What a stream's opener hears. */
export interface StreamHandler {
  head(h: HeadMsg): void;
  /** A body chunk (HTTP) or a whole WebSocket message. */
  data(binary: boolean, body: Bytes): void;
  end(): void;
  close(code: number, reason: string): void;
}

interface Open {
  kind: OpenMsg["kind"];
  h: StreamHandler;
  frag: Bytes[];
  fragLen: number;
}

/** Streams over a session; the device opens them (odd ids). */
export class Mux {
  private streams = new Map<number, Open>();
  private nextId = 1;

  constructor(readonly s: Session) {
    s.onData = (p) => this.onData(p);
    s.onClose = (reason) => this.closeAll(reason);
  }

  private onData(p: Bytes) {
    if (p.length < MUX_HEADER) return this.s.close("tunnel protocol error");
    const op = p[0];
    const id = readU32(p, 1);
    const flags = p[5];
    const body = p.subarray(MUX_HEADER) as Bytes;
    const st = this.streams.get(id);
    if (!st) return;
    switch (op) {
      case OP_HEAD:
        try {
          st.h.head(JSON.parse(dec.decode(body)));
        } catch {
          this.reset(id, 1002, "bad head");
        }
        return;
      case OP_DATA: {
        const binary = (flags & FLAG_BINARY) !== 0;
        if (st.kind !== "ws") return st.h.data(binary, new Uint8Array(body) as Bytes);
        st.fragLen += body.length;
        if (st.fragLen > MAX_WS_MESSAGE) return this.reset(id, 1009, "message too big");
        st.frag.push(new Uint8Array(body) as Bytes);
        if (!(flags & FLAG_FIN)) return;
        const msg = st.frag.length === 1 ? st.frag[0] : concat(...st.frag);
        st.frag = [];
        st.fragLen = 0;
        return st.h.data(binary, msg);
      }
      case OP_END:
        if (st.kind === "http") this.streams.delete(id); // the answer is done; the host has dropped it too
        return st.h.end();
      case OP_CLOSE: {
        this.streams.delete(id);
        let c = { code: 1006, reason: "" };
        try {
          c = { ...c, ...JSON.parse(dec.decode(body)) };
        } catch {
          /* no reason given */
        }
        return st.h.close(c.code, c.reason ?? "");
      }
      default:
        this.s.close("tunnel protocol error");
    }
  }

  private closeAll(reason: string) {
    const all = [...this.streams.values()];
    this.streams.clear();
    for (const st of all) st.h.close(1006, reason);
  }

  open(o: OpenMsg, h: StreamHandler): number {
    if (this.s.closed) throw new Error("the tunnel is closed");
    if (this.streams.size >= 512) throw new Error("too many streams on the tunnel");
    const id = this.nextId;
    this.nextId += 2;
    this.streams.set(id, { kind: o.kind, h, frag: [], fragLen: 0 });
    this.s.send(encodeStreamFrame(OP_OPEN, id, 0, utf8(JSON.stringify(o))));
    return id;
  }

  /** Sends a body chunk or a whole WebSocket message, in fragments. */
  data(id: number, binary: boolean, p: Uint8Array) {
    if (!this.streams.has(id)) return;
    const flags = binary ? FLAG_BINARY : 0;
    let off = 0;
    do {
      const n = Math.min(p.length - off, MAX_CHUNK);
      const last = off + n === p.length;
      this.s.send(encodeStreamFrame(OP_DATA, id, flags | (last ? FLAG_FIN : 0), p.subarray(off, off + n)));
      off += n;
    } while (off < p.length);
  }

  end(id: number) {
    if (this.streams.has(id)) this.s.send(encodeStreamFrame(OP_END, id, 0));
  }

  /** Closes the stream from this side, telling the host. */
  reset(id: number, code: number, reason: string) {
    const st = this.streams.get(id);
    if (!st) return;
    this.streams.delete(id);
    if (!this.s.closed) this.s.send(encodeStreamFrame(OP_CLOSE, id, 0, utf8(JSON.stringify({ code, reason }))));
    st.h.close(code, reason);
  }
}
