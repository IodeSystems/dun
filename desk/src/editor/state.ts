// The editor's state that the rest of the desk sees, kept out of the
// CodeMirror bundle (which loads when the first editor tile opens): the
// finder's visibility, the Vim setting, a tick for buffers' status, and the
// hooks the loaded editor registers.

import { useSyncExternalStore } from "react";

const subs = new Set<() => void>();
let tick = 0;
let finder = false;

function emit() {
  tick++;
  for (const f of subs) f();
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => {
    subs.delete(f);
  };
}

/** Re-renders the caller when any buffer's status or a setting changes. */
export function useTick(): number {
  return useSyncExternalStore(subscribe, () => tick);
}

export const bump = emit;

export function finderOpen(): boolean {
  return finder;
}

export function setFinder(on: boolean) {
  finder = on;
  emit();
}

export function useFinder(): boolean {
  return useSyncExternalStore(subscribe, () => finder);
}

const VIM_KEY = "dun-acp.vim";

export function vimOn(): boolean {
  return localStorage.getItem(VIM_KEY) === "1";
}

export function setVim(on: boolean) {
  if (on) localStorage.setItem(VIM_KEY, "1");
  else localStorage.removeItem(VIM_KEY);
  hooks.vimChanged?.();
  emit();
}

export type BufferStatus = "loading" | "clean" | "dirty" | "conflict" | "error";

/** Set by the editor bundle once it loads. */
export const hooks: {
  save?: (path: string) => void;
  status?: (path: string) => BufferStatus | undefined;
  gotoLine?: (path: string) => void;
  vimChanged?: () => void;
} = {};
