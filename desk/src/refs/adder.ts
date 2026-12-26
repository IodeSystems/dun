// What a chat's file links open (RefLink). The Asks view's "+ artifacts"
// on a file or link went with that view (docs/notes/desk-asks.md phase g).

import { createContext } from "react";

/**
 * Opens a file a message names as a resource tab of its chat (the desk's
 * chats: artifact/ResourceWin.tsx, store.openResource; docs/product.md
 * "Every resource is a node with its own chat, opened as a tab"): its
 * absolute path. A chat with none opens it as before (act.ts).
 */
export const ResOpenContext = createContext<((path: string) => void) | null>(null);
