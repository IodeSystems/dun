// dun-acp's tab capture, in a page of the gateway's own extension inside a
// profile's browser (internal/acpgw/browservideo.go). The gateway opens
// this page, calls dunCapture.connect with a WebSocket URL of its own and a
// secret, and sends, as JSON text:
//
//   {t: "start", stream, target, width, height, families}  capture a page
//   {t: "stop", stream}                                   stop
//   {t: "key", stream}                                    a keyframe, now
//
// A stream is one window's page (target is its CDP target id). The page is
// captured as a MediaStream (chrome.tabCapture: the gateway allowlists this
// extension, so no person's gesture is needed), encoded with WebCodecs'
// VideoEncoder in the first of families the encoder takes, and each chunk
// goes back as a binary message: u16 stream, u8 flags (1: a keyframe),
// f64 timestamp (µs), the chunk's bytes. Text back: {t: "config", stream,
// codec, width, height} before the first chunk of a configuration, and
// {t: "error", stream, message} when a stream cannot go on.
//
// Frames in motion are encoded at a middling quality; once the page has
// been still for 300 ms its last frame is encoded again, sharp.
"use strict";

const streams = new Map();
let ws = null;

function send(o) {
  if (ws && ws.readyState === 1) ws.send(JSON.stringify(o));
}

globalThis.dunCapture = {
  connect(url, secret) {
    return new Promise((resolve, reject) => {
      const s = new WebSocket(url);
      s.binaryType = "arraybuffer";
      s.onopen = () => {
        s.send(secret);
        ws = s;
        resolve("connected");
      };
      s.onerror = () => reject(new Error("cannot reach the gateway at " + url));
      s.onclose = () => {
        if (ws !== s) return;
        ws = null;
        for (const c of streams.values()) c.stop();
        streams.clear();
      };
      s.onmessage = (e) => {
        if (typeof e.data === "string") control(JSON.parse(e.data));
      };
    });
  },
  streams: () => [...streams.keys()],
};

function control(m) {
  const c = streams.get(m.stream);
  if (m.t === "start") {
    if (c) c.stop();
    const n = new Capture(m);
    streams.set(m.stream, n);
    n.start().catch((err) => {
      if (!n.stopped) send({ t: "error", stream: m.stream, message: String((err && err.message) || err) });
      n.stop();
      if (streams.get(m.stream) === n) streams.delete(m.stream);
    });
  } else if (m.t === "stop") {
    if (c) c.stop();
    streams.delete(m.stream);
  } else if (m.t === "key") {
    if (c) c.key();
  }
}

// A codec string for a family at a size: H.264 baseline at the level the
// size needs (3.1, 4.0, 5.1), VP8, VP9 profile 0, AV1 main.
function codecFor(family, w, h) {
  const mbs = Math.ceil(w / 16) * Math.ceil(h / 16);
  switch (family) {
    case "avc1":
      return "avc1.42E0" + (mbs <= 3600 ? "1F" : mbs <= 8192 ? "28" : "33");
    case "vp8":
      return "vp8";
    case "vp09":
      return "vp09.00.40.08";
    case "av01":
      return "av01.0.08M.08";
  }
  return "";
}

// Per-frame quantizers, [in motion, sharp], where the encoder takes them,
// and the encode option that carries them.
const QP = { avc1: [30, 20, "avc"], vp09: [42, 24, "vp9"], av01: [42, 24, "av1"] };

class Capture {
  constructor(m) {
    this.m = m;
    this.id = m.stream;
    this.stopped = false;
    this.needKey = true;
    this.waitKey = false;
    this.last = null;
    this.lastAt = 0;
    this.idle = 0;
    this.ts = 0;
  }

  async start() {
    const m = this.m;
    const targets = await chrome.debugger.getTargets();
    const t = targets.find((x) => x.id === m.target);
    if (!t || t.tabId == null) throw new Error("no page " + m.target + " to capture");
    const me = await chrome.tabs.getCurrent();
    const sid = await chrome.tabCapture.getMediaStreamId({ targetTabId: t.tabId, consumerTabId: me.id });
    const w = Math.max(2, m.width & ~1);
    const h = Math.max(2, m.height & ~1);
    this.media = await navigator.mediaDevices.getUserMedia({
      audio: false,
      video: { mandatory: { chromeMediaSource: "tab", chromeMediaSourceId: sid, minWidth: w, minHeight: h, maxWidth: w, maxHeight: h, maxFrameRate: 30 } },
    });
    if (this.stopped) return this.stop();
    let cfg = null;
    for (const fam of m.families || []) {
      const codec = codecFor(fam, w, h);
      if (!codec) continue;
      const base = { codec, width: w, height: h, framerate: 30, latencyMode: "realtime", hardwareAcceleration: "no-preference" };
      if (fam === "avc1") base.avc = { format: "annexb" };
      if (QP[fam]) {
        const q = { ...base, bitrateMode: "quantizer" };
        if ((await VideoEncoder.isConfigSupported(q)).supported) {
          cfg = q;
          this.qp = QP[fam];
          break;
        }
      }
      const b = { ...base, bitrate: Math.round(Math.min(8e6, Math.max(1e6, w * h * 2))), bitrateMode: "variable" };
      if ((await VideoEncoder.isConfigSupported(b)).supported) {
        cfg = b;
        break;
      }
    }
    if (!cfg) throw new Error("no video encoder here for " + (m.families || []).join(", "));
    if (this.stopped) return this.stop();
    this.enc = new VideoEncoder({
      output: (chunk) => this.out(chunk),
      error: (e) => {
        if (!this.stopped) send({ t: "error", stream: this.id, message: "the encoder: " + e.message });
        this.stop();
      },
    });
    this.enc.configure(cfg);
    send({ t: "config", stream: this.id, codec: cfg.codec, width: w, height: h, quantizer: !!this.qp });
    const track = this.media.getVideoTracks()[0];
    track.onended = () => {
      if (!this.stopped) send({ t: "error", stream: this.id, message: "the capture ended" });
      this.stop();
    };
    this.reader = new MediaStreamTrackProcessor({ track }).readable.getReader();
    this.pump();
  }

  async pump() {
    for (;;) {
      let r;
      try {
        r = await this.reader.read();
      } catch {
        return;
      }
      if (r.done) return;
      const f = r.value;
      if (this.stopped) {
        f.close();
        return;
      }
      if (this.last) this.last.close();
      this.last = f.clone();
      this.lastAt = performance.now();
      // The encoder is behind: this frame is dropped (the next one, or
      // the sharp one, shows what it would have).
      if (this.enc.encodeQueueSize <= 2) this.encode(f, false);
      f.close();
      clearTimeout(this.idle);
      this.idle = setTimeout(() => this.sharpen(), 300);
    }
  }

  encode(f, sharp) {
    if (this.stopped || this.enc.state !== "configured") return;
    // Every chunk a later timestamp than the last, the frame encoded again
    // included.
    this.ts = Math.max(this.ts + 1, f.timestamp);
    const frame = new VideoFrame(f, { timestamp: this.ts });
    const opts = { keyFrame: this.needKey };
    this.needKey = false;
    if (this.qp) opts[this.qp[2]] = { quantizer: sharp ? this.qp[1] : this.qp[0] };
    try {
      this.enc.encode(frame, opts);
    } finally {
      frame.close();
    }
  }

  // The page has been still: its last frame again, sharp (with no
  // per-frame quantizer, encoded twice more to refine it).
  sharpen() {
    if (this.stopped || !this.last) return;
    this.encode(this.last, true);
    if (!this.qp) this.encode(this.last, true);
  }

  // A keyframe now: the next frame's, or the last frame's again when the
  // page is still.
  key() {
    this.needKey = true;
    if (this.last && performance.now() - this.lastAt > 100) this.encode(this.last, true);
  }

  out(chunk) {
    if (!ws || this.stopped) return;
    const key = chunk.type === "key";
    if (this.waitKey && !key) return;
    // The gateway is not taking them as fast as they come: drop until a
    // keyframe, which the next frame is.
    if (ws.bufferedAmount > 4 << 20) {
      this.waitKey = true;
      this.needKey = true;
      return;
    }
    this.waitKey = false;
    const buf = new ArrayBuffer(11 + chunk.byteLength);
    const dv = new DataView(buf);
    dv.setUint16(0, this.id);
    dv.setUint8(2, key ? 1 : 0);
    dv.setFloat64(3, chunk.timestamp);
    chunk.copyTo(new Uint8Array(buf, 11));
    ws.send(buf);
  }

  stop() {
    if (this.stopped) return;
    this.stopped = true;
    clearTimeout(this.idle);
    try {
      this.reader && this.reader.cancel();
    } catch {}
    if (this.media) for (const t of this.media.getTracks()) t.stop();
    try {
      if (this.enc && this.enc.state !== "closed") this.enc.close();
    } catch {}
    if (this.last) this.last.close();
    this.last = null;
  }
}
