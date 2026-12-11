import { useEffect, useRef, useState } from "react";
import { attach, type Attachment } from "../attach";
import { BrowserChip } from "../browser/BrowserChip";
import { Markdown } from "../markdown/Markdown";
import { openFiles } from "../editor/open";
import { openTerminal } from "../term/open";
import { status, toolPart, type Ask, type ToolPart } from "../session";
import { commandOf, ToolCard, ToolParts } from "../tools/ToolCard";
import * as store from "../store";
import { commandIn, matchCommands, slashQuery } from "../slash";

// skey is the session's key (hosts.ts sessionKey): its host, agent and id.
export function SessionTile({ skey }: { skey: string }) {
  const s = store.useStore((st) => st.sessions[skey]);
  const phone = store.useStore((st) => st.phone); // Enter is a new line there; Send sends
  const [text, setText] = useState("");
  const [atts, setAtts] = useState<Attachment[]>([]);
  const [dropping, setDropping] = useState(false);
  const log = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const input = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const hold = useRef<{ timer?: ReturnType<typeof setTimeout>; fired: boolean }>({ fired: false });
  const [holding, setHolding] = useState(false);
  // The slash menu: the caret (it decides what is being typed), the row
  // picked, and the text Esc closed it for.
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  const [shut, setShut] = useState<string | null>(null);

  // The field grows with what is typed, up to a third of the screen.
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, Math.round(innerHeight * 0.35)) + "px";
  }, [text]);

  useEffect(() => {
    const el = log.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  });

  if (!s) return <div className="pane muted">Reattaching…</div>;
  const st = status(s);
  const q = slashQuery(text, caret);
  const menu = q === null || shut === text ? [] : matchCommands(s.commands, q, 8);
  const cur = Math.min(pick, Math.max(menu.length - 1, 0));
  const typed = commandIn(text, s.commands);
  const complete = (name: string) => {
    const rest = text.replace(/^\/\S*\s?/, "");
    const v = "/" + name + " " + rest;
    setText(v);
    setPick(0);
    const at = name.length + 2;
    setCaret(at);
    requestAnimationFrame(() => input.current?.setSelectionRange(at, at));
    input.current?.focus();
  };
  const canSend = (!!text.trim() || atts.length > 0) && !s.ended && !s.working;
  const send = () => {
    if (!canSend) return;
    void store.prompt(skey, text, atts.map((a) => a.block));
    atts.forEach((a) => a.preview && URL.revokeObjectURL(a.preview));
    setText("");
    setAtts([]);
  };
  const add = async (files: Iterable<File>) => {
    const { ok, refused } = await attach(files, store.promptCaps(s.host, s.agent));
    if (ok.length) setAtts((v) => [...v, ...ok]);
    if (refused.length) store.toast("Not attached: " + refused.join("; "));
    input.current?.focus();
  };
  const drop = (id: string) =>
    setAtts((v) => {
      v.find((a) => a.id === id)?.preview && URL.revokeObjectURL(v.find((a) => a.id === id)!.preview!);
      return v.filter((a) => a.id !== id);
    });
  // Send: a tap sends; a long press picks files to attach.
  const LONG_PRESS = 450;
  const sendPress = {
    onPointerDown: (e: React.PointerEvent) => {
      if (e.button !== 0) return;
      hold.current.fired = false;
      clearTimeout(hold.current.timer);
      setHolding(true);
      hold.current.timer = setTimeout(() => {
        hold.current.fired = true;
        setHolding(false);
        navigator.vibrate?.(15);
        picker.current?.click();
      }, LONG_PRESS);
    },
    onPointerUp: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onPointerLeave: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onPointerCancel: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onContextMenu: (e: React.MouseEvent) => e.preventDefault(),
    onClick: (e: React.MouseEvent) => {
      e.preventDefault();
      if (hold.current.fired) {
        hold.current.fired = false;
        return;
      }
      send();
    },
  };
  const hasFiles = (e: React.DragEvent) => Array.from(e.dataTransfer.types).includes("Files");

  return (
    <div
      className={"pane session" + (dropping ? " dropping" : "")}
      onDragEnter={(e) => {
        if (!hasFiles(e) || s.ended) return;
        e.preventDefault();
        setDropping(true);
      }}
      onDragOver={(e) => {
        if (!hasFiles(e) || s.ended) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
        if (!dropping) setDropping(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
      }}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setDropping(false);
        if (!s.ended) void add(Array.from(e.dataTransfer.files));
      }}
    >
      {dropping && <div className="dropHint">Drop to attach</div>}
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
          if (it.kind === "user") return <div key={i} className="msg user">{it.text.trim()}</div>;
          if (it.kind === "agent")
            return (
              <div key={i} className="msg agent">
                <Markdown text={it.text} cwd={s.cwd} host={s.workspace} />
              </div>
            );
          if (it.kind === "thought") return <div key={i} className="msg thought">{it.text}</div>;
          if (it.kind === "note") return <div key={i} className="msg note">{it.text}</div>;
          if (it.kind !== "tool") return null;
          const t = s.tools[it.id];
          if (!t) return null;
          return <ToolCard key={i} t={t} cwd={s.cwd} host={s.workspace} />;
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
        {s.ask && <AskCard ask={s.ask} cwd={s.cwd} host={s.workspace} />}
        {s.ended && <div className="msg note">This session ended: {s.ended}.</div>}
      </div>
      <form
        className="composer"
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <div className="cField">
          {atts.length > 0 && (
            <div className="cAtts">
              {atts.map((a) => (
                <span key={a.id} className="cAtt" title={a.name}>
                  {a.preview ? <img src={a.preview} alt="" /> : <span className="cDoc">📄</span>}
                  <span className="cName">{a.name}</span>
                  <button type="button" className="cX" aria-label={"Remove " + a.name} onClick={() => drop(a.id)}>
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}
          {menu.length > 0 && (
            <ul className="cSlash" role="listbox" aria-label="Commands">
              {menu.map((c, i) => (
                <li
                  key={c.name}
                  role="option"
                  aria-selected={i === cur}
                  className={i === cur ? "on" : undefined}
                  onMouseDown={(e) => {
                    e.preventDefault(); // keep the field focused
                    complete(c.name);
                  }}
                >
                  <span className="cSlashName">/{c.name}</span>
                  {c.hint && <span className="cSlashHint">{c.hint}</span>}
                  {c.description && <span className="cSlashDesc">{c.description}</span>}
                </li>
              ))}
            </ul>
          )}
          <label className="sr" htmlFor={"p-" + skey}>
            Message {s.agent}
          </label>
          <textarea
            id={"p-" + skey}
            ref={input}
            rows={1}
            value={text}
            disabled={!!s.ended}
            placeholder={s.commands.length ? `Message ${s.agent}… (/ for commands)` : `Message ${s.agent}…`}
            aria-autocomplete="list"
            aria-expanded={menu.length > 0}
            title={typed?.hint ? `/${typed.name} ${typed.hint}` : undefined}
            onChange={(e) => {
              setText(e.target.value);
              setCaret(e.target.selectionStart ?? e.target.value.length);
              setPick(0);
            }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
            onPaste={(e) => {
              const files = Array.from(e.clipboardData.files);
              if (files.length) {
                e.preventDefault();
                void add(files);
              }
            }}
            onKeyDown={(e) => {
              if (menu.length > 0 && !e.nativeEvent.isComposing) {
                const k = e.key;
                if (k === "ArrowDown" || k === "ArrowUp") {
                  e.preventDefault();
                  setPick((cur + (k === "ArrowDown" ? 1 : menu.length - 1)) % menu.length);
                  return;
                }
                if (k === "Tab" || (k === "Enter" && !e.shiftKey && menu[cur].name !== q)) {
                  e.preventDefault();
                  complete(menu[cur].name);
                  return;
                }
                if (k === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setShut(text);
                  return;
                }
              }
              if (e.key === "Enter" && !e.shiftKey && !phone && !e.nativeEvent.isComposing) {
                e.preventDefault();
                send();
              }
            }}
          />
          <div className="cBar">
            <button type="button" className="cIcon" aria-label={"Files in " + s.cwd} title={"Files in " + s.cwd} onClick={() => openFiles(s.workspace, s.cwd)}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />
              </svg>
            </button>
            <button type="button" className="cIcon" aria-label={"Terminal in " + s.cwd} title={"Terminal in " + s.cwd} onClick={() => openTerminal(s.workspace, s.cwd, "down", true)}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <rect x="3" y="5" width="18" height="14" rx="2" />
                <path d="M7 10l3 2-3 2M12.5 15h4.5" />
              </svg>
            </button>
            <BrowserChip s={s} />
            {s.modes.length > 0 && (
              <select className="cMode" aria-label="Mode" value={s.mode} onChange={(e) => void store.setMode(skey, e.target.value)}>
                {s.modes.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            )}
            <span className="grow" />
            {st === "working" ? (
              <button type="button" className="cSend stop" aria-label="Stop" title="Stop" onClick={() => store.cancel(skey)}>
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <rect x="7" y="7" width="10" height="10" rx="2" />
                </svg>
              </button>
            ) : (
              <button
                type="submit"
                className={"cSend" + (canSend ? " ready" : "") + (holding ? " holding" : "")}
                aria-disabled={!canSend}
                aria-label="Send (hold to attach files)"
                title={phone ? "Send · hold to attach files" : "Send (Enter) · hold to attach files, or drop them here"}
                {...sendPress}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <path d="M12 19V6M6 11.5 12 5.5l6 6" />
                </svg>
              </button>
            )}
          </div>
        </div>
        <input
          ref={picker}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            const files = Array.from(e.target.files ?? []);
            e.target.value = "";
            if (files.length) void add(files);
          }}
        />
      </form>
    </div>
  );
}

// Permission options: refusals on the left, then the broader allows, the
// narrowest allow on the right as the primary action.
const order: Record<string, number> = { reject_always: 0, reject_once: 1, allow_always: 2, allow_once: 3 };

function AskCard({ ask, cwd, host }: { ask: Ask; cwd: string; host: string }) {
  const p = ask.params;
  const opts: { optionId: string; name: string; kind: string }[] = [...(p.options ?? [])].sort((a, b) => (order[a.kind] ?? 2) - (order[b.kind] ?? 2));
  const allowIdx = opts.map((o) => o.kind.startsWith("reject")).lastIndexOf(true);
  const title = p.toolCall?.title ?? "The agent asks";
  return (
    <div className="ask" role="group" aria-label="The agent asks">
      <div className="askHead">{title}</div>
      {/* What is asked for: the edit as a diff, the command, its text. */}
      {commandOf({ kind: p.toolCall?.kind, rawInput: p.toolCall?.rawInput }) && <div className="tcmd mono">$ {commandOf({ kind: p.toolCall?.kind, rawInput: p.toolCall?.rawInput })}</div>}
      <ToolParts parts={(p.toolCall?.content ?? []).map(toolPart).filter((x: ToolPart | null): x is ToolPart => !!x)} cwd={cwd} host={host} />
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
