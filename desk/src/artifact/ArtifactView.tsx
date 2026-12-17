// A document beside the conversation that controls it (Carl 2026-12-16:
// "a chat with artifact"): the document large on one side, its context
// quiet under it, the chat on the other; stacked on a phone. A bar (an
// ask's answer controls) runs along the bottom. Layout only.

import type { ReactNode } from "react";
import * as store from "../store";
import "./artifact.css";

export function ArtifactView({ doc, context, chat, bar, label }: { doc: ReactNode; context?: ReactNode; chat: ReactNode; bar?: ReactNode; label?: string }) {
  const phone = store.useStore((s) => s.phone);
  return (
    <div className={"artView" + (phone ? " stacked" : "")} aria-label={label}>
      <div className="artDoc">
        {doc}
        {context && <aside className="artContext">{context}</aside>}
      </div>
      <div className="artChat">{chat}</div>
      {bar && <div className="artBar">{bar}</div>}
    </div>
  );
}
