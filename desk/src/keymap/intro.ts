// The keyboard intro (Carl 2026-12-11: "probably needs intro tutorial"):
// four small steps in a card by the bottom bar, each done by pressing the
// key it teaches. It shows once per device (this browser), the first time
// the desk opens after the keymap changed, and again from the palette or
// the Keyboard shortcuts table. Skip, Esc or finishing it ends it for good.
// The old keymap kept no flag of Shift Shift's use, so its first card tells
// everyone, once, that Shift Shift is gone. Pure, but for the flag's
// storage, so the steps are tested (intro.test.ts).

export const INTRO_KEY = "dun-acp.keysIntro";

export type IntroEvent = "palette-open" | "mode-on" | "mode-move" | "mode-off" | "emacs" | "help-open" | "next" | "skip";

export interface Intro {
  step: number; // 0 the palette, 1 keyboard mode, 2 text boxes, 3 where it all is
  entered: boolean; // step 1: keyboard mode came on
  moved: boolean; // step 1: a focus moved in it
  done: boolean;
}

export const STEPS = 4;
export const start = (): Intro => ({ step: 0, entered: false, moved: false, done: false });

/** The intro after ev. A step's own key moves it on; Next skips one; Skip ends it. */
export function advance(s: Intro, ev: IntroEvent): Intro {
  if (s.done) return s;
  const next = (): Intro => (s.step + 1 >= STEPS ? { ...s, done: true } : { ...s, step: s.step + 1 });
  if (ev === "skip") return { ...s, done: true };
  if (ev === "next") return next();
  switch (s.step) {
    case 0:
      return ev === "palette-open" ? next() : s;
    case 1:
      if (ev === "mode-on") return { ...s, entered: true };
      if (ev === "mode-move" && s.entered) return { ...s, moved: true };
      if (ev === "mode-off" && s.entered) return next();
      return s;
    case 2:
      return ev === "emacs" ? next() : s;
    case 3:
      return ev === "help-open" ? next() : s;
  }
  return s;
}

interface Flags {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
}

/** Whether the intro shows on its own: not yet finished or skipped on this device. */
export function due(st: Flags | null): boolean {
  try {
    return !!st && st.getItem(INTRO_KEY) !== "done";
  } catch {
    return false;
  }
}

export function markDone(st: Flags | null) {
  try {
    st?.setItem(INTRO_KEY, "done");
  } catch {
    /* private mode: it shows again next time */
  }
}
