// Whether the side bar shows a line under a session's name (Carl
// 2026-12-12, on the side bar's snippet: "Make a configuration for both"):
// names only, while active (the default: under a session that waits on
// the person or works, what it asks or its last message; an idle one is
// its name alone), or always. Kept in this browser, as the keyboard's
// settings are (keymap/prefs.ts). The switcher always shows the line.

import { useSyncExternalStore } from "react";
import type { Status } from "../session";

export type SnippetMode = "names" | "active" | "always";

export const SNIPPET_KEY = "dun-acp.navSnippet";
export const snippetModes: { id: SnippetMode; label: string; tip: string }[] = [
  { id: "names", label: "Names only", tip: "each session's name, nothing under it" },
  { id: "active", label: "While active", tip: "what a session asks, or its last message, while it waits on you or works" },
  { id: "always", label: "Always", tip: "every session's last message under its name" },
];

const subs = new Set<() => void>();

/** The setting: "active" unless this browser keeps another. */
export function snippetMode(): SnippetMode {
  try {
    const v = typeof localStorage !== "undefined" ? localStorage.getItem(SNIPPET_KEY) : null;
    return v === "names" || v === "always" ? v : "active";
  } catch {
    return "active"; // a sandboxed frame
  }
}

export function setSnippetMode(m: SnippetMode) {
  try {
    if (m === "active") localStorage.removeItem(SNIPPET_KEY);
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
    () => "active" as SnippetMode,
  );
}

/** Whether a session's row in the side bar shows its line, under mode. */
export function showsSnippet(mode: SnippetMode, status: Status): boolean {
  if (mode === "names") return false;
  return mode === "always" || status === "waiting" || status === "working";
}
