// "+ artifacts" on a file or link in a chat (the Asks view: Carl
// 2026-12-22, "when we view them in chat, we should add them to artifacts
// instead" of listing every one a chat names). A view whose chat belongs
// to something with artifacts provides it; a chat elsewhere has none, and
// its links show as before.

import { createContext } from "react";

export interface RefAdder {
  /** Adds ref (a file's absolute path, a link) to the artifacts. */
  add(ref: string): void;
  /** Whether ref is one already. */
  has(ref: string): boolean;
}

export const RefAdderContext = createContext<RefAdder | null>(null);
