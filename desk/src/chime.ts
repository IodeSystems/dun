// The chime: a short sound when an agent finishes a turn or starts waiting
// on the person (a permission ask), unless the person is already looking at
// that session (its window focused and the page visible). Synthesized with
// Web Audio, so there is no asset; browsers only let a page make sound after
// the person has interacted with it, so the context is made on the first
// key or pointer press. Off with localStorage "dunacp.chime" = "off"
// (toggleChime); the phone also vibrates.

import { focusedOf } from "./phone/model";
import { sessionKey } from "./hosts";
import * as store from "./store";

export type ChimeKind = "done" | "ask";

const KEY = "dunacp.chime";
let ctx: AudioContext | undefined;

export function chimeOn(): boolean {
  try {
    return localStorage.getItem(KEY) !== "off";
  } catch {
    return true;
  }
}

export function toggleChime(): boolean {
  const on = !chimeOn();
  try {
    localStorage.setItem(KEY, on ? "on" : "off");
  } catch {
    /* private mode: stays on */
  }
  if (on) play("done");
  return on;
}

function audio(): AudioContext | undefined {
  if (!ctx) {
    const C = window.AudioContext ?? (window as any).webkitAudioContext;
    if (!C) return undefined;
    ctx = new C();
  }
  if (ctx.state === "suspended") void ctx.resume();
  return ctx;
}

// Notes (Hz) and their start offsets (s): "done" falls (a settled two-note
// chime), "ask" rises (a question), a third higher and repeated.
export const NOTES: Record<ChimeKind, [number, number][]> = {
  done: [
    [880, 0],
    [659.25, 0.12],
  ],
  ask: [
    [659.25, 0],
    [880, 0.12],
    [880, 0.3],
  ],
};

export function play(kind: ChimeKind) {
  if (!chimeOn()) return;
  if (kind === "ask") navigator.vibrate?.([30, 60, 30]);
  const a = audio();
  if (!a || a.state !== "running") return;
  const t0 = a.currentTime + 0.01;
  for (const [f, at] of NOTES[kind]) {
    const o = a.createOscillator();
    const g = a.createGain();
    o.type = "sine";
    o.frequency.value = f;
    g.gain.setValueAtTime(0, t0 + at);
    g.gain.linearRampToValueAtTime(0.12, t0 + at + 0.015);
    g.gain.exponentialRampToValueAtTime(0.0001, t0 + at + 0.6);
    o.connect(g).connect(a.destination);
    o.start(t0 + at);
    o.stop(t0 + at + 0.65);
  }
}

/** What changed between two snapshots of the sessions that deserves a
 *  chime: a turn that ended, a question that appeared. Exported for tests. */
export function changes(
  before: Record<string, { working: boolean; ask?: unknown; ended?: string }>,
  after: Record<string, { working: boolean; ask?: unknown; ended?: string }>,
): { key: string; kind: ChimeKind }[] {
  const out: { key: string; kind: ChimeKind }[] = [];
  for (const [key, s] of Object.entries(after)) {
    const b = before[key];
    if (!b) continue; // a session just attached (a reload's replay): no sound
    if (s.ask && !b.ask) out.push({ key, kind: "ask" });
    else if (b.working && !s.working && !s.ended) out.push({ key, kind: "done" });
  }
  return out;
}

function watching(key: string): boolean {
  if (document.visibilityState !== "visible" || !document.hasFocus()) return false;
  const st = store.get();
  const w = st.wins[focusedOf(st.layout) ?? ""];
  return !!w && w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key;
}

let started = false;
/** Starts listening; called once at startup. */
export function startChime() {
  if (started) return;
  started = true;
  const unlock = () => audio();
  addEventListener("pointerdown", unlock, { capture: true });
  addEventListener("keydown", unlock, { capture: true });
  let prev = store.get().sessions;
  store.subscribe(() => {
    const now = store.get().sessions;
    if (now === prev) return;
    const found = changes(prev, now).filter((c) => !watching(c.key));
    prev = now;
    if (found.length) play(found.some((c) => c.kind === "ask") ? "ask" : "done");
  });
}
