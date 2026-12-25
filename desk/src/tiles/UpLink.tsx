// A chat's link up (docs/product.md "Title bar, middle"): on a chat with a
// parent, the chain above it, each a link, its ask's main chat first; a
// phone shows the parent only, "‹ <parent>", one tap up. Read from the
// host's model (model/chain.ts), so it holds for a stream started in
// another folder as for a hosted sub-agent, at any depth.

import type { Up } from "../model/chain";
import * as store from "../store";
import "../tools/toolwin.css";

export function UpLink({ host, up, phone }: { host: string; up: Up[]; phone: boolean }) {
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
    </nav>
  );
}
