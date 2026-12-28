// A sub-agent's chat (agents/child.ts): child N of an owner session, its
// conversation drawn as a session's rows, and a message bar whose words go
// to the child as its next input (the engine's agent tell; the TUI's agent
// scope does the same). A child has no questions or approvals of its own:
// they are its owner's, so one open in the owner's session is said here
// with the way to it. Signals only: one title line, no boxes; Send on the
// right.

import { useEffect, useId, useState, useSyncExternalStore } from "react";
import * as store from "../store";
import { askTitle } from "../session";
import { LogRow as Row } from "../tiles/SessionTile";
import * as child from "./child";
import "./child.css";

type AgentWin = Extract<store.Win, { kind: "agent" }>;

export function ChildTile({ win }: { win: AgentWin }) {
  const ownerKey = child.parentOf(win);
  const key = child.childKey(ownerKey, win.child);
  const fieldId = useId(); // its own per mount (tiles/chat.ts composerField)
  const owner = store.useStore((s) => s.sessions[ownerKey]);
  const phone = store.useStore((s) => s.phone);
  const v = useSyncExternalStore(child.subscribe, () => child.viewOf(key));
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const connected = !!owner?.connected;

  useEffect(() => {
    store.holdOwner(win.host, win.agent, win.sessionId, win.cwd);
    child.want(key, win);
  }, [key]);

  // The view is live while the window shows and the owner is attached:
  // asked for again at each attach (a new connection watches nothing).
  useEffect(() => {
    if (!connected) return;
    void store.childRequest(ownerKey, "_dun/agent/view", win.child);
    return () => void store.childRequest(ownerKey, "_dun/agent/leave", win.child);
  }, [ownerKey, win.child, connected]);

  const send = async () => {
    const t = text.trim();
    if (!t || sending) return;
    setSending(true);
    const ok = await store.childRequest(ownerKey, "_dun/agent/tell", win.child, t);
    setSending(false);
    if (ok) setText("");
  };

  const s = v?.s;
  const items = s?.items ?? [];
  const title = child.childTitle(v, win.child);
  const ownerAsk = owner?.ask;
  const canSend = !!text.trim() && connected && !sending;
  return (
    <div className="pane session childView" aria-label={`Sub-agent ${win.child}: ${title}`}>
      <p className="childHead" title={v?.prompt || undefined}>
        <span className="childN">sub-agent {win.child}</span> {title}
      </p>
      <div className="log">
        {!connected && <div className="msg note">Reaching its owner session…</div>}
        {ownerAsk && (
          <div className="msg note">
            Its owner session asks: {askTitle(ownerAsk)}.{" "}
            <button type="button" className="linkish" onClick={() => store.reopenSession(ownerKey, phone ? "tab" : "new")}>
              Answer it there
            </button>
          </div>
        )}
        {v?.told && <div className="msg note childTold">{v.told}</div>}
        {s &&
          items
            .map((it, at) => <Row key={at} at={at} it={it} t={it.kind === "tool" ? s.tools[it.id] : undefined} cwd={win.cwd} host={win.host} skey={key} />)
            .reverse()}
        {v?.loaded && items.length === 0 && <p className="muted">Nothing in its conversation yet.</p>}
        {!v?.loaded && connected && <p className="muted">Loading its conversation…</p>}
      </div>
      <form
        className="composer"
        onSubmit={(e) => {
          e.preventDefault();
          void send();
        }}
      >
        <div className="cField">
          <label className="sr" htmlFor={fieldId}>
            Message sub-agent {win.child}
          </label>
          <textarea
            id={fieldId}
            data-chat={key}
            rows={1}
            value={text}
            placeholder={`Message sub-agent ${win.child}…`}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !phone && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void send();
              }
            }}
          />
          <div className="cBarBare">
            <button type="submit" className={"cSend" + (canSend ? " ready" : "")} aria-disabled={!canSend} aria-label="Send to the sub-agent" title="Send: its next message (Enter)">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M12 19V6M6 11.5 12 5.5l6 6" />
              </svg>
            </button>
          </div>
        </div>
      </form>
    </div>
  );
}
