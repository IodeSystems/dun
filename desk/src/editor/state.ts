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

// Files written or changed on disk, as the open buffers hear of them (a
// save, an agent's write, a change from outside): the files window reads
// its folder and its git state again on each.
let fileChanges = 0;

export function noteFileChange() {
  fileChanges++;
  emit();
}

export function useFileChanges(): number {
  return useSyncExternalStore(subscribe, () => fileChanges);
}

export function finderOpen(): boolean {
  return finder;
}

let finderOn: string | undefined;

/** Opens or closes the finder; it finds files on host, else on the focused window's host. */
export function setFinder(on: boolean, host?: string) {
  finder = on;
  finderOn = on ? host : undefined;
  emit();
}

/** The host the finder was opened for, if one was named. */
export function finderHost(): string | undefined {
  return finderOn;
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

/** Set by the editor bundle once it loads. A file is a host and a path. */
export const hooks: {
  save?: (host: string, path: string) => void;
  status?: (host: string, path: string) => BufferStatus | undefined;
  gotoLine?: (host: string, path: string) => void;
  vimChanged?: () => void;
} = {};
