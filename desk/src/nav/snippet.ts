// Whether the side bar shows what a session last did, after its state on
// the line under its name (Carl 2026-12-12, on the side bar's snippet:
// "Make a configuration for both"; the state and the folder always show,
// docs/product.md principle 12): never; while active (under a session that waits on the person or
// works, its line; an idle one is its name alone); or always (the default
// since the folding side bar, whose mockup draws a line under every row:
// SessRows.tsx rowLine). Kept in this browser, as the keyboard's settings
// are (keymap/prefs.ts). The switcher always shows the line.

import { useSyncExternalStore } from "react";
import type { Status } from "../session";

export type SnippetMode = "names" | "active" | "always";

export const SNIPPET_KEY = "dun-acp.navSnippet";
export const snippetModes: { id: SnippetMode; label: string; tip: string }[] = [
  { id: "names", label: "Never", tip: "under each session's name, its state and folder only" },
  { id: "active", label: "While active", tip: "what a session asks, or what it last did, while it waits on you or works" },
  { id: "always", label: "Always", tip: "what every session last did, under its name" },
];

const subs = new Set<() => void>();

/** The setting: "always" unless this browser keeps another. */
export function snippetMode(): SnippetMode {
  try {
    const v = typeof localStorage !== "undefined" ? localStorage.getItem(SNIPPET_KEY) : null;
    return v === "names" || v === "active" ? v : "always";
  } catch {
    return "always"; // a sandboxed frame
  }
}

export function setSnippetMode(m: SnippetMode) {
  try {
    if (m === "always") localStorage.removeItem(SNIPPET_KEY);
    else localStorage.setItem(SNIPPET_KEY, m);
  } catch {
    /* private mode: not kept */
  }
  for (const f of subs) f();
}

export function useSnippetMode(): SnippetMode {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    snippetMode,
    () => "always" as SnippetMode,
  );
}

/** Whether a session's row in the side bar shows its line, under mode. */
export function showsSnippet(mode: SnippetMode, status: Status): boolean {
  if (mode === "names") return false;
  return mode === "always" || status === "waiting" || status === "working";
}
