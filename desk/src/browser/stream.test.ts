import { describe, expect, it } from "vitest";
import { agentChoices, browserNameError, toBrowsers } from "./browsers";
import { decodable, parseFrame, VideoSink, videoMeta, type Decoder } from "./stream";

function jpegMsg(meta: object, jpeg: number[]): ArrayBuffer {
  const m = new TextEncoder().encode(JSON.stringify(meta));
  const b = new Uint8Array(5 + m.length + jpeg.length);
  b[0] = 1;
  new DataView(b.buffer).setUint32(1, m.length);
  b.set(m, 5);
  b.set(jpeg, 5 + m.length);
  return b.buffer;
}

function chunkMsg(key: boolean, ts: number, data: number[]): ArrayBuffer {
  const b = new Uint8Array(10 + data.length);
  b[0] = 2;
  b[1] = key ? 1 : 0;
  new DataView(b.buffer).setFloat64(2, ts);
  b.set(data, 10);
  return b.buffer;
}

describe("parseFrame", () => {
  it("reads a screencast frame: its metadata and its JPEG", () => {
    const f = parseFrame(jpegMsg({ deviceWidth: 640, deviceHeight: 480, pageScaleFactor: 1 }, [0xff, 0xd8, 1, 2]));
    expect(f?.kind).toBe("jpeg");
    if (f?.kind !== "jpeg") return;
    expect(f.meta?.deviceWidth).toBe(640);
    expect([...f.jpeg]).toEqual([0xff, 0xd8, 1, 2]);
  });
  it("reads a video chunk: keyframe, timestamp, bytes", () => {
    const f = parseFrame(chunkMsg(true, 123456.5, [9, 8, 7]));
    expect(f).toMatchObject({ kind: "chunk", key: true, timestamp: 123456.5 });
    if (f?.kind === "chunk") expect([...f.data]).toEqual([9, 8, 7]);
    expect(parseFrame(chunkMsg(false, 1, []))).toMatchObject({ key: false });
  });
  it("refuses what it does not know, or what is cut short", () => {
    expect(parseFrame(new Uint8Array([7, 1, 2]).buffer)).toBeNull();
    expect(parseFrame(new Uint8Array([1, 0, 0, 0, 9, 1]).buffer)).toBeNull();
    expect(parseFrame(new Uint8Array([2, 1, 0]).buffer)).toBeNull();
    expect(parseFrame(new ArrayBuffer(0))).toBeNull();
  });
});

class FakeDecoder implements Decoder {
  state = "unconfigured";
  config: unknown = null;
  decoded: { type: string; timestamp: number }[] = [];
  failNext = false;
  constructor(
    private output: (f: unknown) => void,
    private error: (e: Error) => void,
  ) {}
  configure(c: unknown) {
    this.config = c;
    this.state = "configured";
  }
  decode(c: { type: "key" | "delta"; timestamp: number }) {
    if (this.failNext) {
      this.failNext = false;
      this.state = "closed";
      this.error(new Error("bad chunk"));
      return;
    }
    this.decoded.push({ type: c.type, timestamp: c.timestamp });
    this.output({ ts: c.timestamp });
  }
  reset() {
    this.state = "unconfigured";
  }
  close() {
    this.state = "closed";
  }
}

function sink() {
  const decs: FakeDecoder[] = [];
  const drawn: unknown[] = [];
  let keys = 0;
  let now = 0;
  let gaveUp = "";
  const s = new VideoSink(
    {
      decoder: (o, e) => {
        const d = new FakeDecoder(o, e);
        decs.push(d);
        return d;
      },
      draw: (f) => drawn.push(f),
      keyframe: () => keys++,
      giveUp: (why) => (gaveUp = why),
    },
    () => now,
  );
  return { s, decs, drawn, keys: () => keys, tick: (ms: number) => (now += ms), gaveUp: () => gaveUp };
}

describe("VideoSink", () => {
  it("decodes from a keyframe on, dropping deltas before it and asking for one", () => {
    const t = sink();
    t.s.chunk(true, 1, new Uint8Array()); // before any configuration: dropped
    t.s.configure("avc1.42E01F", 640, 400);
    t.s.chunk(false, 2, new Uint8Array());
    expect(t.keys()).toBe(1);
    t.s.chunk(false, 3, new Uint8Array());
    expect(t.keys()).toBe(1); // at most every half second
    t.s.chunk(true, 4, new Uint8Array());
    t.s.chunk(false, 5, new Uint8Array());
    expect(t.decs[0].decoded).toEqual([
      { type: "key", timestamp: 4 },
      { type: "delta", timestamp: 5 },
    ]);
    expect(t.drawn.length).toBe(2);
    expect(t.s.dropped).toBe(3);
    expect(t.decs[0].config).toMatchObject({ codec: "avc1.42E01F", codedWidth: 640, codedHeight: 400 });
  });

  it("after a decoder error, makes it again and waits for a keyframe", () => {
    const t = sink();
    t.s.configure("vp8", 320, 200);
    t.s.chunk(true, 1, new Uint8Array());
    t.decs[0].failNext = true;
    t.s.chunk(false, 2, new Uint8Array());
    expect(t.keys()).toBe(1);
    expect(t.decs.length).toBe(2);
    expect(t.decs[1].state).toBe("configured");
    t.tick(1000);
    t.s.chunk(false, 3, new Uint8Array()); // still waiting
    t.s.chunk(true, 4, new Uint8Array());
    expect(t.decs[1].decoded).toEqual([{ type: "key", timestamp: 4 }]);
  });

  it("a new configuration waits for its keyframe", () => {
    const t = sink();
    t.s.configure("avc1.42E01F", 640, 400);
    t.s.chunk(true, 1, new Uint8Array());
    t.s.configure("avc1.42E01F", 800, 600);
    t.s.chunk(false, 2, new Uint8Array());
    expect(t.decs[0].decoded.length).toBe(1);
    expect(t.s.configured).toBe("avc1.42E01F");
  });

  it("gives up after failing again and again", () => {
    const t = sink();
    t.s.configure("vp8", 320, 200);
    for (let i = 0; i < 7; i++) {
      t.decs[t.decs.length - 1].failNext = true;
      t.s.chunk(true, i, new Uint8Array());
    }
    expect(t.gaveUp()).toMatch(/keeps failing/);
  });
});

describe("decodable", () => {
  it("is the families the decoder takes, best first; none without WebCodecs", async () => {
    expect(await decodable(undefined)).toEqual([]);
    const dec = { isConfigSupported: async (c: { codec: string }) => ({ supported: c.codec !== "vp09.00.40.08" }) };
    expect(await decodable(dec)).toEqual(["avc1", "vp8"]);
  });
});

describe("videoMeta", () => {
  it("maps a video by the page's size and zoom", () => {
    expect(videoMeta({ width: 390, height: 844, pageScale: 0.4 })).toEqual({ deviceWidth: 390, deviceHeight: 844, pageScaleFactor: 0.4, offsetTop: 0 });
    expect(videoMeta(null)).toBeNull();
  });
});

describe("named browsers", () => {
  it("reads a list answer by either name of its fields (profiles before 2026-12-17)", () => {
    const one = { name: "work", agents: [], created: "", open: false, windows: 0 };
    expect(toBrowsers({ browsers: [one], engines: [], throwaway: "shell", browserDefault: "chrome", browsersOK: true })).toEqual({ browsers: [one], engines: [], throwaway: "shell", browserDefault: "chrome", browsersOK: true });
    expect(toBrowsers({ profiles: [one], engines: [], throwaway: "shell", profileDefault: "chrome", profilesOK: true })).toEqual({ browsers: [one], engines: [], throwaway: "shell", browserDefault: "chrome", browsersOK: true });
  });
  it("checks a name as the gateway does", () => {
    expect(browserNameError("work")).toBeNull();
    expect(browserNameError("My work 2")).toBeNull();
    expect(browserNameError("")).toMatch(/name/);
    expect(browserNameError("../x")).toMatch(/Letters/);
    expect(browserNameError(".hidden")).toMatch(/Letters/);
    expect(browserNameError("x".repeat(65))).toMatch(/64/);
  });
  it("offers the host's agents and any the list names", () => {
    expect(agentChoices(["claude", "dun"], ["dun", "gone"])).toEqual([
      { name: "claude", allowed: false },
      { name: "dun", allowed: true },
      { name: "gone", allowed: true },
    ]);
  });
});
