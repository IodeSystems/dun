// A document beside the conversation that controls it (Carl 2026-12-16:
// "a chat with artifact"): the document large on one side, its context
// quiet under it, the chat on the other. A bar (an ask's answer controls)
// runs along the bottom. Layout only.
//
// On a phone (Carl 2026-12-17, the mockup's D): one column, two tabs at
// the top, Artifact (the landing view) and Chat. The Artifact view is the
// document, then the context as one closed line; its foot, pinned, is the
// bar's one row of actions and the composer. The composer is one, the
// same on both tabs: a draft stays as the tabs switch, and each tab keeps
// its scroll (both stay mounted; the other is only hidden).

import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import * as store from "../store";
import "./artifact.css";

export type ArtifactTab = "artifact" | "chat";

export interface ArtifactViewProps {
  doc: ReactNode;
  context?: ReactNode;
  chat: ReactNode;
  bar?: ReactNode;
  label?: string;
  /** The phone's: the one composer, under both tabs; the tab shown and switching it. */
  composer?: ReactNode;
  tab?: ArtifactTab;
  onTab?: (t: ArtifactTab) => void;
}

export function ArtifactView(p: ArtifactViewProps) {
  const phone = store.useStore((s) => s.phone);
  if (phone) return <PhoneArtifact {...p} />;
  const { doc, context, chat, bar, label } = p;
  return (
    <div className="artView" aria-label={label}>
      <div className="artDoc">
        {doc}
        {context && <aside className="artContext">{context}</aside>}
      </div>
      <div className="artChat">{chat}</div>
      {bar && <div className="artBar">{bar}</div>}
    </div>
  );
}

function PhoneArtifact({ doc, context, chat, bar, label, composer, tab = "artifact", onTab }: ArtifactViewProps) {
  const [ctx, setCtx] = useState(false);
  const pane = useRef<HTMLDivElement>(null);
  const kept = useRef(0);
  // The artifact's scroll, kept across a visit to Chat.
  useLayoutEffect(() => {
    const el = pane.current;
    if (el && tab === "artifact") el.scrollTop = kept.current;
  }, [tab]);
  const go = (t: ArtifactTab) => {
    if (t === tab) return;
    if (tab === "artifact" && pane.current) kept.current = pane.current.scrollTop;
    onTab?.(t);
  };
  return (
    <div className="artView phone" aria-label={label}>
      <div className="artTabs" role="tablist" aria-label="Artifact or chat">
        {(["artifact", "chat"] as const).map((t) => (
          <button key={t} type="button" role="tab" aria-selected={tab === t} className={"artTab" + (tab === t ? " on" : "")} onClick={() => go(t)}>
            {t === "artifact" ? "Artifact" : "Chat"}
          </button>
        ))}
      </div>
      <div ref={pane} className={"artPane artDoc" + (tab === "artifact" ? "" : " off")} role="tabpanel" aria-label="Artifact" aria-hidden={tab !== "artifact"}>
        {doc}
        {context && (
          <div className="artCtx">
            <button type="button" className="artCtxLine" aria-expanded={ctx} onClick={() => setCtx(!ctx)}>
              Context
            </button>
            {ctx && <aside className="artContext">{context}</aside>}
          </div>
        )}
      </div>
      <div className={"artPane artChat" + (tab === "chat" ? "" : " off")} role="tabpanel" aria-label="Chat" aria-hidden={tab !== "chat"}>
        <p className="artChatNote">Discussing. Answer on Artifact.</p>
        {chat}
      </div>
      <div className="artFoot">
        {tab === "artifact" && bar && <div className="artBar">{bar}</div>}
        {composer}
      </div>
    </div>
  );
}
