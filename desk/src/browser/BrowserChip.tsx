// The browser window a session holds, as a row of the composer's computer
// menu (tiles/Composer.tsx): "Browser" and its page; choosing it shows the
// window (opening it beside the session if this desk does not show it).
// No row while the session holds none.

import * as store from "../store";
import { openSessionBrowser } from "./open";
import { useSessionBrowser } from "./owners";
import type { Session } from "../session";
import type { Row } from "../tiles/cbar";

const pageOf = (b: { title?: string; url: string }) => b.title || b.url.replace(/^https?:\/\//, "") || "blank";
const show = (s: Session) => void openSessionBrowser(s.workspace, s.agent, s.id, store.get().phone ? "tab" : "new");

/** The browser's row, or null while the session holds no browser. */
export function useBrowserRow(s: Session): Row | null {
  const b = useSessionBrowser(s.workspace, s.agent, s.id);
  return b ? { kind: "action", label: "Browser", hint: pageOf(b), onSelect: () => show(s) } : null;
}
