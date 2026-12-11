// A session's identity (ident.ts) in the desk: its icon, and the colour a
// window takes from the session it is (a session window) or the session
// that owns it (a browser window, browser/owners.ts).

import type { CSSProperties } from "react";
import { useBrowserInfo } from "./browser/owners";
import { sessionKey, winSessionKey } from "./hosts";
import { identOf, rects, type Ident } from "./ident";
import type { Win } from "./store";
import "./ident.css";

export function IdentIcon({ skey, size = 14, title }: { skey: string; size?: number; title?: string }) {
  const id = identOf(skey);
  return (
    <svg className="ident" width={size} height={size} viewBox="0 0 6 6" shapeRendering="crispEdges" role={title ? "img" : undefined} aria-label={title} aria-hidden={title ? undefined : true}>
      {title && <title>{title}</title>}
      <rect width="6" height="6" rx="1" fill={id.color} fillOpacity={0.16} />
      <g fill={id.color}>
        {rects(id.cells).map((p) => (
          <rect key={p.x * 10 + p.y} x={p.x} y={p.y} width="1" height="1" />
        ))}
      </g>
    </svg>
  );
}

/** The session key a window shows its identity for: its session, or the session owning its browser. */
export function useWinIdentKey(w: Win | undefined): string | undefined {
  const b = useBrowserInfo(w?.kind === "browser" ? w.host : "", w?.kind === "browser" ? w.browser : "");
  if (w?.kind === "session") return winSessionKey(w);
  if (w?.kind === "browser" && b?.agent && b.sessionId) return sessionKey(w.host, b.agent, b.sessionId);
  return undefined;
}

export function useWinIdent(w: Win | undefined): Ident | undefined {
  const k = useWinIdentKey(w);
  return k ? identOf(k) : undefined;
}

/** A tile's style and class for its window's identity colour (ident.css). */
export function identStyle(id: Ident | undefined): {
  className: string;
  style?: CSSProperties;
} {
  return id ? { className: " ident", style: { "--ident": id.color } as CSSProperties } : { className: "" };
}

/** A tab's icon for a window with an identity; nothing for the rest. */
export function WinIdentIcon({ win, size = 14 }: { win: Win | undefined; size?: number }) {
  const k = useWinIdentKey(win);
  return k ? <IdentIcon skey={k} size={size} /> : null;
}
