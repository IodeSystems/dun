// The side bar's mode keys (nav/modes.tsx): in keyboard mode (the palette
// key twice), 1 … 9 pick the mode at that place. Not Ctrl/Cmd+digit: browsers keep
// those for switching tabs and a page cannot have them. Pure, so it is tested.

export interface KeyLike {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

/** The index of the mode e picks among count modes, or null: not a mode key. */
export function modeIndexOf(e: KeyLike, count: number): number | null {
  if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return null;
  const i = "123456789".indexOf(e.key);
  return i >= 0 && i < count ? i : null;
}

/** A remembered mode, if it is still one of ids; else the first. */
export function restoredMode(saved: string | null, ids: string[]): string {
  return saved && ids.includes(saved) ? saved : ids[0];
}
