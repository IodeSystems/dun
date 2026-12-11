import { useEffect, useRef, useState } from "react";
import { absolute, openFile } from "../editor/open";
import { status, type Ask } from "../session";
import * as store from "../store";

export function SessionTile({ sessionId }: { sessionId: string }) {
  const s = store.useStore((st) => st.sessions[sessionId]);
  const phone = store.useStore((st) => st.phone); // Enter is a new line there; Send sends
  const [text, setText] = useState("");
  const log = useRef<HTMLDivElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    const el = log.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  });

  if (!s) return <div className="pane muted">Reattaching…</div>;
  const st = status(s);
  const send = () => {
    if (!text.trim() || s.working) return;
    void store.prompt(sessionId, text);
    setText("");
  };

  return (
    <div className="pane session">
      <div
        className="log"
        ref={log}
        onScroll={(e) => {
          const el = e.currentTarget;
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
      >
        {s.items.length === 0 && <p className="muted">A new session in {s.cwd}.</p>}
        {s.items.map((it, i) => {
          if (it.kind === "user") return <div key={i} className="msg user">{it.text}</div>;
          if (it.kind === "agent") return <div key={i} className="msg agent">{it.text}</div>;
          if (it.kind === "thought") return <div key={i} className="msg thought">{it.text}</div>;
          if (it.kind === "note") return <div key={i} className="msg note">{it.text}</div>;
          if (it.kind !== "tool") return null;
          const t = s.tools[it.id];
          if (!t) return null;
          return (
            <div key={i} className="tool">
              <div className="toolHead mono">
                <span className={"tstat " + t.status}>{label(t.status)}</span>
                <span>{t.title}</span>
              </div>
              {t.locations.length > 0 && (
                <div className="locs">
                  {t.locations.map((l, j) => (
                    <button key={j} className="loc mono" title="Open in an editor" onClick={() => openFile(absolute(l.path, s.cwd), { line: l.line ?? undefined })}>
                      {l.path.startsWith(s.cwd + "/") ? l.path.slice(s.cwd.length + 1) : l.path}
                      {l.line ? `:${l.line}` : ""}
                    </button>
                  ))}
                </div>
              )}
              {t.content.length > 0 && <div className="toolBody mono">{t.content.join("\n")}</div>}
            </div>
          );
        })}
        {s.plan.length > 0 && (
          <div className="plan">
            <div className="planHead">Plan</div>
            {s.plan.map((p, i) => (
              <div key={i} className={"planItem " + p.status}>
                {p.status === "completed" ? "✓" : p.status === "in_progress" ? "→" : "○"} {p.content}
              </div>
            ))}
          </div>
        )}
        {s.ask && <AskCard ask={s.ask} />}
        {s.ended && <div className="msg note">This session ended: {s.ended}.</div>}
      </div>
      <form
        className="prompt"
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <label className="sr" htmlFor={"p-" + sessionId}>
          Message {s.agent}
        </label>
        <textarea
          id={"p-" + sessionId}
          rows={2}
          value={text}
          disabled={!!s.ended}
          placeholder={phone ? `Message ${s.agent}…` : `Message ${s.agent}… (Enter sends, Shift+Enter is a new line)`}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey && !phone && !e.nativeEvent.isComposing) {
              e.preventDefault();
              send();
            }
          }}
        />
        <div className="promptSide">
          {s.modes.length > 0 && (
            <select aria-label="Mode" value={s.mode} onChange={(e) => void store.setMode(sessionId, e.target.value)}>
              {s.modes.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          )}
          {st === "working" ? (
            <button type="button" onClick={() => store.cancel(sessionId)}>
              Stop
            </button>
          ) : (
            <button type="submit" className="primary" disabled={!text.trim() || !!s.ended}>
              Send
            </button>
          )}
        </div>
      </form>
    </div>
  );
}

function label(s: string) {
  return s === "completed" ? "done" : s === "in_progress" ? "running" : s;
}

// Permission options: refusals on the left, then the broader allows, the
// narrowest allow on the right as the primary action.
const order: Record<string, number> = { reject_always: 0, reject_once: 1, allow_always: 2, allow_once: 3 };

function AskCard({ ask }: { ask: Ask }) {
  const p = ask.params;
  const opts: { optionId: string; name: string; kind: string }[] = [...(p.options ?? [])].sort((a, b) => (order[a.kind] ?? 2) - (order[b.kind] ?? 2));
  const allowIdx = opts.map((o) => o.kind.startsWith("reject")).lastIndexOf(true);
  const title = p.toolCall?.title ?? "The agent asks";
  return (
    <div className="ask" role="group" aria-label="The agent asks">
      <div className="askHead">{title}</div>
      {p.toolCall?.content?.map((c: any, i: number) =>
        c.type === "content" && c.content?.type === "text" ? (
          <div key={i} className="askBody mono">
            {c.content.text}
          </div>
        ) : null,
      )}
      <div className="askButtons">
        {opts.map((o, i) => (
          <span key={o.optionId} className="askSlot">
            {i === allowIdx + 1 && <span className="grow" />}
            <button className={i === opts.length - 1 && !o.kind.startsWith("reject") ? "primary" : ""} onClick={() => ask.answer({ outcome: { outcome: "selected", optionId: o.optionId } })}>
              {o.name}
            </button>
          </span>
        ))}
      </div>
    </div>
  );
}
