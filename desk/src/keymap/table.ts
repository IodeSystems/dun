// The desk's keys, as the Keyboard shortcuts table and keyboard mode's bar
// show them: one list, per platform. The one place the desk's help is: no
// bar of hints stands on the desk or in the palette (Carl 2026-12-12).

export interface KeyRow {
  keys: string;
  what: string;
}
export interface KeySection {
  title: string;
  rows: KeyRow[];
}

/** The palette's keys on this platform, the main one first. */
export function paletteKeys(mac: boolean, altMeta: boolean): string[] {
  if (mac) return ["⌘K", altMeta ? "⌥X" : "Ctrl K"];
  return ["Alt X", "Ctrl K"];
}

/** Keyboard mode's keys, for its bar while it is on. */
export function modeKeys(): [string, string][] {
  return [
    ["h j k l / arrows", "focus"],
    ["H J K L", "move"],
    ["f", "maximize"],
    ["r", "resize"],
    ["o", "own window"],
    ["1–9", "side bar view: 1 sessions, 2 projects"],
    ["d", "debug panel"],
    ["Esc", "leave"],
  ];
}

export const resizeKeys: [string, string][] = [
  ["l j / → ↓", "grow"],
  ["h k / ← ↑", "shrink"],
  ["Esc / Enter", "back to keyboard mode"],
];

export function keyTable(mac: boolean, altMeta: boolean): KeySection[] {
  const [p1, p2] = paletteKeys(mac, altMeta);
  const meta = mac ? (altMeta ? "⌥" : "Esc ") : "Alt ";
  const M = (l: string) => (mac && altMeta ? "⌥" + l : meta + l);
  return [
    {
      title: "Anywhere",
      rows: [
        { keys: mac ? `⌘K${altMeta ? ", ⌥X" : ""} anywhere; Ctrl K outside a text box` : `${p1} anywhere; ${p2} outside a text box`, what: "the palette: sessions, windows, files; > for commands" },
        { keys: `${p1} ${p1}`, what: "keyboard mode (the palette key again while the palette is empty)" },
        { keys: mac ? "⌘P, or Ctrl P outside a text box" : "Ctrl P outside a text box", what: "find a file" },
        { keys: mac ? "⌘B, or Ctrl B outside a text box" : "Ctrl B outside a text box", what: "the side bar" },
        { keys: mac ? "⌘S" : "Ctrl S", what: "save the focused editor" },
        { keys: "In a text box", what: "the palette's commands (> Find a file, > Side bar) reach the rest" },
      ],
    },
    {
      title: "The palette and the file finder",
      rows: [
        { keys: "↑ ↓", what: "choose" },
        { keys: "Enter", what: "open here" },
        { keys: mac ? "⌘ Enter" : "Ctrl Enter", what: "open split right" },
        { keys: "Shift Enter", what: "open split down" },
        { keys: "@host", what: "only that host's (the palette)" },
        { keys: ">", what: "commands (the palette)" },
        { keys: "path:line", what: "go to a line (the file finder)" },
        { keys: "Esc", what: "close" },
        { keys: "", what: "Drag a tab to move it, split with it, or give it its own window." },
      ],
    },
    {
      title: "Keyboard mode (sticky until Esc, the palette key or a click)",
      rows: [
        { keys: "h j k l, arrows", what: "focus left, down, up, right" },
        { keys: "H J K L, Shift arrows", what: "move the tile" },
        { keys: "f", what: "maximize the focused tile, or restore it" },
        { keys: "r", what: "resize: h j k l, then Esc" },
        { keys: "o", what: "pop out into its own window" },
        { keys: "1 … 9", what: "the side bar's mode" },
        { keys: "d", what: "the debug panel" },
        { keys: "b", what: "the side bar" },
        { keys: "Tab, [ ]", what: "the last tile; the previous, next tab" },
        { keys: "n, v, s", what: "new: here, split right, split down (in the palette)" },
        { keys: "q", what: "close the focused window" },
      ],
    },
    {
      title: "Text boxes (Emacs keys; lines are the text's own, not its wrapping)",
      rows: [
        { keys: "Ctrl A, Ctrl E", what: "line start, line end" },
        { keys: `Ctrl B, Ctrl F; ${M("B")}, ${M("F")}`, what: "back, forward a character; a word" },
        { keys: "Ctrl P, Ctrl N", what: "previous, next line; on the first or last, the list's Up / Down" },
        { keys: "Ctrl D", what: "delete forward" },
        { keys: `${M("D")}, ${meta === "Esc " ? "Esc Backspace" : mac ? "⌥⌫" : "Alt Backspace"}`, what: "kill a word forward, back" },
        { keys: "Ctrl K, Ctrl U", what: "kill to the line's end (at the end, the newline), to its start" },
        { keys: M("W"), what: "copy the selection" },
        { keys: `Ctrl Y, ${M("Y")}`, what: "yank; right after, the older kill instead" },
        { keys: "", what: "Kills in a row join; kills and copies also go to the clipboard. Ctrl W is the browser's (it closes the tab): use " + (mac ? "⌥⌫" : "Alt Backspace") + "." },
      ],
    },
  ];
}
