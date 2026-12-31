// A chat's composer (docs/product.md "The composer is on everything the
// person can chat with"; docs/dun-acp.md "The message bar", "The
// composer's bar"): the field, the slash menu, the attachments and the
// bar with Send, bound to one chat (skey), or to one not made yet
// (pending: its first send starts it). The draft is drafts.ts's, the
// one writer: two composers on one chat show one draft. Under the chat's
// log in a tile (SessionTile.tsx), or in a phone screen's foot apart
// from it (phone/Shell.tsx); a send takes every log of the chat back to
// its newest (chat.ts toLatest).

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { attach, type Attachment } from "../attach";
import { useBrowserRow } from "../browser/BrowserChip";
import { CBar, type Placed } from "./CBar";
import { stepsFor, type Row } from "./cbar";
import { CheckMenu, checkMoreRows, Jobs, jobsRow, ModeMenu, modeMoreRow, PcMenu, pcRows, planRow, PlanButton, UsageStack, WeightPop } from "./Composer";
import { doneWhen, endKind, modeOf, planIcon, running, usageNums, weightOf } from "./composer";
import { layoutConfig } from "../forms/settings";
import { configRow, usageRow } from "../forms/Settings";
import * as fold from "../tools/fold";
import { toolRows, ToolsMenu } from "../tools/ToolsMenu";
import * as store from "../store";
import * as drafts from "../drafts";
import { commandIn, matchCommands, slashQuery } from "../slash";
import { IconPlug } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import { status, type Session } from "../session";
import { StopAsk, useStopPress } from "./StopAsk";
import * as history from "./history";
import { composerKeys } from "./composerkeys";
import { focusComposer, toLatest, useChatSession, type Pending } from "./chat";
import { composerName } from "./SessionTile";

const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
/** The Send now keys' name: ⌘↵ on a Mac, Ctrl+↵ elsewhere. */
export const nowKeys = mac ? "⌘↵" : "Ctrl+↵";

/** Attaches files to chat skey's draft (a pick, a paste, a drop on the chat), or says why not. */
export async function attachTo(skey: string, files: Iterable<File>) {
  const s = store.get().sessions[skey];
  if (!s) return;
  const { ok, refused } = await attach(files, store.promptCaps(s.host, s.agent));
  if (ok.length) {
    const d = drafts.draftOf(skey);
    drafts.setDraft(skey, d.text, [...d.atts, ...ok]);
  }
  if (refused.length) store.toast("Not attached: " + refused.join("; "));
  focusComposer(skey);
}

/**
 * Chat skey's composer. discussion: a discussion's (an item's chat, an
 * ask's): its placeholder names what it is about, and its bar is Send
 * and the spend alone.
 */
export function ChatComposer({ skey, discussion, about, pending }: { skey: string; discussion?: boolean; /** What it is about, named in the composer: "Ask about <about>…". */ about?: string; pending?: Pending }) {
  const s = useChatSession(skey, pending);
  const held = store.useStore((st) => !!st.sessions[skey]);
  const handOff = !held && pending ? pending.onSend : undefined;
  const phone = store.useStore((st) => st.phone); // Enter is a new line there; Send sends
  const fieldId = useId(); // its own per mount: two composers bind one chat (chat.ts composerField)
  const { text, atts } = drafts.useDraft(skey);
  const setText = (v: string) => drafts.setDraft(skey, v);
  const setAtts = (f: (v: Attachment[]) => Attachment[]) => drafts.setDraft(skey, drafts.draftOf(skey).text, f(drafts.draftOf(skey).atts));
  const walk = useRef<history.Walk | null>(null); // Up/Down through sent messages (history.ts), until a keystroke
  const input = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const hold = useRef<{ timer?: ReturnType<typeof setTimeout>; fired: boolean }>({ fired: false });
  const [holding, setHolding] = useState(false);
  // The slash menu: the caret (it decides what is being typed), the row
  // picked, and the text Esc closed it for.
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  const [shut, setShut] = useState<string | null>(null);

  // The field grows with what is typed, up to half the window, and
  // scrolls only past that: a scroll bar on a field that fits was a
  // rounding (a fractional line height measured a pixel short).
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    const fit = () => {
      el.style.height = "auto";
      const cap = Math.round(innerHeight * 0.5);
      const h = el.scrollHeight;
      el.style.height = Math.min(h, cap) + "px";
      el.style.overflowY = h > cap ? "auto" : "hidden";
    };
    fit();
    let w = el.clientWidth;
    let frame = 0;
    // In the next frame: a height set in the observer's own callback is a
    // "ResizeObserver loop" error in the browser's log.
    const ro = new ResizeObserver(() => {
      if (el.clientWidth !== w) {
        w = el.clientWidth; // a narrower tile wraps the text again
        cancelAnimationFrame(frame);
        frame = requestAnimationFrame(fit);
      }
    });
    ro.observe(el);
    addEventListener("resize", fit);
    return () => {
      cancelAnimationFrame(frame);
      ro.disconnect();
      removeEventListener("resize", fit);
    };
  }, [text]);

  const working0 = !!s && (status(s) === "working" || (status(s) === "waiting" && s.working));
  // Stop's two layers (StopAsk.tsx): with something running under the
  // session, Stop asks Stop agent or Stop all; with nothing, it stops.
  const stop = useStopPress(s?.host ?? "", s?.agent ?? "", s?.id ?? "", () => store.cancel(skey));
  const [stopErr, setStopErr] = useState("");
  const [stoppingAll, setStoppingAll] = useState(false);
  const closeStop = stop.close;
  useEffect(() => {
    if (!working0) closeStop();
  }, [working0]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!s) return null;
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
  // While the agent works, Stop stands where Send is (composer.ts endKind);
  // once something is typed Send is back and queues (into the turn, or for
  // its end), and Send now (⌘↵) stops the turn and sends.
  const canSend = (!!text.trim() || atts.length > 0) && !s.ended;
  const clear = () => {
    atts.forEach((a) => a.preview && URL.revokeObjectURL(a.preview));
    drafts.setDraft(skey, "", []);
  };
  const send = () => {
    if (!canSend) return;
    history.remember(text);
    walk.current = null;
    if (handOff) handOff(text);
    else store.send(skey, text, atts.map((a) => a.block));
    clear();
    toLatest(skey, "auto");
  };
  const sendNow = () => {
    if (s.ended) return;
    history.remember(text);
    walk.current = null;
    if (handOff) handOff(text);
    else store.sendNow(skey, text, atts.map((a) => a.block));
    clear();
    toLatest(skey, "auto");
  };
  const working = working0;
  const ctx = s.usage ? usageNums(s.usage) : null; // the phone's ring round Send
  const add = (files: Iterable<File>) => attachTo(skey, files);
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

  return (
    <form
      className="composer"
      onMouseDown={(e) => {
        // A press on the box's background (around the text, between the
        // buttons) puts the caret in the text, as on a text field.
        const t = e.target as HTMLElement;
        if (t.closest("button, a, input, textarea, select, label, [role=button], [role=listbox], [role=menu], [role=dialog], [contenteditable]")) return;
        e.preventDefault();
        input.current?.focus();
      }}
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
        <label className="sr" htmlFor={fieldId}>
          {discussion ? (about ? `Ask about ${about}` : "Ask about this item") : `Message ${composerName(s)}`}
        </label>
        <textarea
          id={fieldId}
          data-chat={skey}
          ref={input}
          rows={1}
          value={text}
          disabled={!!s.ended}
          placeholder={
            working
              ? discussion && about
                ? `Ask about ${about}… (queued while it replies)`
                : phone
                ? "Queue a message…"
                : `Queue a message · ${nowKeys} send now`
              : discussion
                ? about
                  ? `Ask about ${about}…`
                  : "Ask about this item…"
                : s.commands.length
                ? `Message ${composerName(s)}… (/ for commands)`
                : `Message ${composerName(s)}…`
          }
          aria-autocomplete="list"
          aria-expanded={menu.length > 0}
          title={typed?.hint ? `/${typed.name} ${typed.hint}` : undefined}
          onChange={(e) => {
            walk.current = null;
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
          onKeyDown={(e) =>
            // The composer's keys (composerkeys.ts), the slash menu's between.
            composerKeys(
              e,
              {
                text,
                set: (v, c) => {
                  setText(v);
                  setCaret(c);
                },
                phone,
                send,
                sendNow,
                walk,
              },
              (e) => {
                if (menu.length === 0) return false;
                const k = e.key;
                if (k === "ArrowDown" || k === "ArrowUp") {
                  e.preventDefault();
                  setPick((cur + (k === "ArrowDown" ? 1 : menu.length - 1)) % menu.length);
                  return true;
                }
                if (k === "Tab" || (k === "Enter" && !e.shiftKey && menu[cur].name !== q)) {
                  e.preventDefault();
                  complete(menu[cur].name);
                  return true;
                }
                if (k === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setShut(text);
                  return true;
                }
                return false;
              },
            )
          }
        />
        {stop.ask && (
          <StopAsk
            d={stop.ask}
            what="this session"
            busy={stoppingAll}
            err={stopErr}
            onClose={() => {
              setStopErr("");
              stop.close();
            }}
            onAgent={() => {
              setStopErr("");
              stop.close();
              store.cancel(skey);
            }}
            onAll={async () => {
              setStoppingAll(true);
              const e = await store.stopAll(s.host, s.agent, s.id);
              setStoppingAll(false);
              if (e) setStopErr(e);
              else {
                setStopErr("");
                stop.close();
              }
            }}
          />
        )}
        <ComposerBar
          s={s}
          phone={phone}
          bare={discussion}
          end={
            endKind(working, canSend) === "stop" ? (
              <button
                type="button"
                className="cSend stop"
                aria-label="Stop"
                title={s.stopping ? "Stopping…" : `Stop: asks first when sub-agents or commands run under it (${nowKeys} stops the turn alone)`}
                disabled={s.stopping || stop.asking}
                onClick={() => void stop.press()}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <rect x="7" y="7" width="10" height="10" rx="2" />
                </svg>
              </button>
            ) : (
              <button
                type="submit"
                className={"cSend" + (canSend ? " ready" : "") + (holding ? " holding" : "")}
                aria-disabled={!canSend}
                aria-label={(working ? "Queue (hold to attach files)" : "Send (hold to attach files)") + (phone && ctx ? " · " + ctx.title : "")}
                title={
                  working
                    ? phone
                      ? "Queue for the agent · hold to attach files"
                      : `Queue for the agent (Enter) · ${nowKeys} stops the turn and sends now`
                    : phone
                      ? "Send · hold to attach files"
                      : "Send (Enter) · hold to attach files, or drop them here"
                }
                {...sendPress}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <path d="M12 19V6M6 11.5 12 5.5l6 6" />
                </svg>
              </button>
            )
          }
        />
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
  );
}

/** The composer's bar (CBar.tsx, Composer.tsx; docs/dun-acp.md, "The
 *  composer's bar"): the computer (files, terminal, browser), then on
 *  the desktop the tool calls and MCP; the background jobs in the middle;
 *  done when, the model's weight, the plan, the context and cost on the
 *  right. An icon with nothing behind it is not drawn. What does not fit
 *  folds in the order cbar.ts gives. */
function ComposerBar({ s, phone, end, bare }: { s: Session; phone: boolean; end: React.ReactNode; bare?: boolean }) {
  fold.useFolds(); // the tool calls' rows read the view
  const browser = useBrowserRow(s);
  // bare is fixed for a tile: the hooks below never change order. A
  // discussion's chat (an artifact's, a review's) has its spend too.
  if (bare)
    return (
      <div className="cBarBare">
        <UsageStack s={s} />
        {end}
      </div>
    );
  const skey = s.key;
  const l = layoutConfig(s.config);
  const mcp = () => openMCP({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd });
  const mcpRow: Row = { kind: "action", label: "MCP servers & rules", onSelect: mcp };
  const pc = pcRows(s, browser);
  if (phone) pc.push(toolRows(skey), mcpRow);
  const items: Placed[] = [{ key: "pc", rows: pc, bar: (extra: Row[]) => <PcMenu s={s} rows={[...pc, ...extra]} browser={!!browser} /> }];
  if (!phone) {
    items.push({ key: "tools", bar: <ToolsMenu skey={skey} />, rows: [toolRows(skey)] });
    items.push({
      key: "mcp",
      rows: [mcpRow],
      bar: (
        <button type="button" className="cIcon" aria-label="Servers and rules for this session" title="MCP servers & rules: this session's, its project's and the host's" onClick={mcp}>
          <IconPlug />
        </button>
      ),
    });
  }
  if (running(s.jobs).length) items.push({ key: "jobs", mid: true, bar: <Jobs s={s} compact={phone} />, compact: <Jobs s={s} compact />, rows: [jobsRow(s)] });
  const m = modeOf(s.modes, s.mode);
  if (m) items.push({ key: "mode", right: true, bar: <ModeMenu s={s} m={m} />, rows: [modeMoreRow(s, m.name)] });
  const d = doneWhen(l);
  if (d) items.push({ key: "check", right: true, bar: <CheckMenu s={s} d={d} />, rows: checkMoreRows(s, d) });
  const w = weightOf(l);
  if (w) items.push({ key: "weight", right: true, bar: <WeightPop s={s} w={w} />, rows: [...l.pickers, ...l.rest].map((o) => configRow(o, skey, s.configBusy?.includes(o.id) ?? false)) });
  const p = planIcon(s.plan, !!s.ask);
  if (p) items.push({ key: "plan", right: true, bar: <PlanButton s={s} count={p.count} label={p.label} />, rows: [planRow(s, p.count)] });
  const usage = usageRow(s);
  if (usage) items.push({ key: "usage", right: true, bar: <UsageStack s={s} />, compact: <UsageStack s={s} compact />, rows: [usage] });
  const keys = items.map((i) => i.key);
  const steps = useMemo(() => stepsFor(keys), [keys.join()]);
  return <CBar items={items} steps={steps} end={end} />;
}
