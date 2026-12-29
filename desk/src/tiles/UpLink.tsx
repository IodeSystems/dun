// A chat's link up (docs/product.md "Title bar, middle"): on a chat with a
// parent, the chain above it, each a link, its ask's main chat (its root)
// first; a phone shows the parent only, "‹ <parent>", one tap up. Then how
// many children it has ("2 children"): they are rows under it in the side
// bar's tree. Read from the host's model (model/chain.ts), so it holds for
// a stream started in another folder as for a hosted sub-agent, at any
// depth.

import type { Up } from "../model/chain";
import * as store from "../store";
import "../tools/toolwin.css";

export function UpLink({ host, up, kids = 0, phone }: { host: string; up: Up[]; kids?: number; phone: boolean }) {
  const open = (u: Up) =>
    store.openMaker({
      host,
      agent: u.agent,
      sessionId: u.sessionId,
      cwd: u.cwd,
    });
  const shown = phone ? up.slice(-1) : up;
  return (
    <nav className="subOf upLink" aria-label="Up">
      {shown.map((u, i) => (
        <span key={u.id}>
          {phone && "‹ "}
          <button type="button" className="twMaker" aria-label={"Up to " + u.title} title={"Open " + u.title} onClick={() => open(u)}>
            {u.title}
          </button>
          {!phone && (i < shown.length - 1 ? " › " : " ›")}
        </span>
      ))}
      {kids > 0 && (
        <span className="upKids" title="Its children are under it in the side bar">
          {shown.length === 0 ? "" : phone ? " · " : " "}
          {kids === 1 ? "1 child" : kids + " children"}
        </span>
      )}
    </nav>
  );
}
