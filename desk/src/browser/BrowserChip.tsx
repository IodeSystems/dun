// The browser window a session holds, in the session window: an icon in
// the message bar, coloured as active (its page is in the tooltip), that
// shows the window (opening it beside the session if
// this desk does not show it). Nothing while the session holds none.

import { identOf } from "../ident";
import * as store from "../store";
import { openSessionBrowser } from "./open";
import { useSessionBrowser } from "./owners";
import type { Session } from "../session";
import type { Row } from "../tiles/cbar";
import "../ident.css";

const pageOf = (b: { title?: string; url: string }) => b.title || b.url.replace(/^https?:\/\//, "") || "blank";
const show = (s: Session) => void openSessionBrowser(s.workspace, s.agent, s.id, store.get().phone ? "tab" : "right");

/** The chip as a row of the message bar's "⋮" menu, or null while the
 *  session holds no browser. */
export function useBrowserRow(s: Session): Row | null {
  const b = useSessionBrowser(s.workspace, s.agent, s.id);
  return b ? { kind: "action", label: "Browser: " + pageOf(b), onSelect: () => show(s) } : null;
}

export function BrowserChip({ s }: { s: Session }) {
  const b = useSessionBrowser(s.workspace, s.agent, s.id);
  if (!b) return null;
  const page = pageOf(b);
  return (
    <button
      type="button"
      className="cIcon bChip active"
      style={{ "--ident": identOf(s.key).color } as React.CSSProperties}
      title={`This session's browser: ${b.title ? b.title + " — " : ""}${b.url}`}
      aria-label={`Show this session's browser: ${page}`}
      onClick={() => show(s)}
    >
      <svg className="globe" viewBox="0 0 24 24" aria-hidden="true">
        <circle cx="12" cy="12" r="8.5" />
        <path d="M3.5 12h17M12 3.5c2.6 2.4 3.8 5.2 3.8 8.5s-1.2 6.1-3.8 8.5M12 3.5C9.4 5.9 8.2 8.7 8.2 12s1.2 6.1 3.8 8.5" />
      </svg>
    </button>
  );
}
