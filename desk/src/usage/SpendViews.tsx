// Spend drawn (docs/product.md "Spend is partitioned by chat"; spend.ts):
// the window choice every figure shares, a chat's breakdown by chat (the
// composer's spend, tapped), and the host's report by context, ask and
// chat (UsageWin.tsx). Lines, not boxes: a name and its figure, each line
// opening its chat.

import { useState } from "react";
import { folderName } from "../hosts";
import * as store from "../store";
import type { Session } from "../session";
import { chatName, openChat, spendCost, spendNote, spendText, useChatSpend, type ChatSpend, type HostSpend, type SpendChat } from "./spend";
import { CHOICES, dayOf, setSpendWindow, toWindow, useSpendWindow, useWindowBounds, windowName, type SpendWindow } from "./spendwindow";

const same = (a: SpendWindow, b: SpendWindow) => JSON.stringify(a) === JSON.stringify(b);

/** The window every spend figure is for: one choice, kept on the device. */
export function WindowChoice({ w }: { w: SpendWindow }) {
  const today = dayOf(new Date());
  const [range, setRange] = useState(w.kind === "range");
  const [from, setFrom] = useState(w.kind === "range" ? w.from : today);
  const [to, setTo] = useState(w.kind === "range" ? w.to : today);
  const pick = (f: string, t: string) => {
    setFrom(f);
    setTo(t);
    const r = toWindow({ kind: "range", from: f, to: t });
    if (r) setSpendWindow(r);
  };
  return (
    <div className="spendWin">
      <div className="cChoices" role="radiogroup" aria-label="Spend window">
        {CHOICES.map((c) => (
          <button
            key={c.label}
            type="button"
            role="radio"
            aria-checked={!range && same(c.w, w)}
            className={!range && same(c.w, w) ? "on" : ""}
            onClick={() => {
              setRange(false);
              setSpendWindow(c.w);
            }}
          >
            {c.label}
          </button>
        ))}
        <button type="button" role="radio" aria-checked={range} className={range ? "on" : ""} onClick={() => (setRange(true), pick(from, to))}>
          Range
        </button>
      </div>
      {range && (
        <div className="spendRange">
          <input type="date" aria-label="From" value={from} max={to} onChange={(e) => pick(e.target.value, to)} />
          <span className="muted">to</span>
          <input type="date" aria-label="To" value={to} min={from} max={today} onChange={(e) => pick(from, e.target.value)} />
        </div>
      )}
    </div>
  );
}

/** How deep chat c sits under root: by its parents among chats (the
 *  host's tree: a stream under the ask that started it), else by its id. */
function depth(c: string, root: string, chats: SpendChat[]): number {
  const up = new Map(chats.map((x) => [x.chat, x.parent]));
  let n = 0;
  for (let x: string | undefined = c; x && x !== root && n < 32; x = up.get(x)) n++;
  return n || (c === root ? 0 : c.slice(root.length).split(".").length - 1);
}

/** A chat's lines: each chat's own figure, a sub-chat under its parent. */
function ChatLines({ host, root, chats, hint, title }: { host: string; root: string; chats: SpendChat[]; hint?: { agent?: string; cwd?: string }; title?: string }) {
  const sessions = store.useStore((s) => s.sessions);
  return (
    <ul className="spendList" aria-label="By chat">
      {chats.map((c) => (
        <li key={c.chat}>
          <button type="button" className="spendLine" style={{ paddingLeft: 8 + 14 * depth(c.chat, root, chats) }} onClick={() => openChat(host, c.chat, hint)} title={`Open ${c.chat}`}>
            <span className="spendName">{chatName(sessions, host, c.chat, c.chat === root ? title : undefined)}</span>
            <span className="spendFig">{spendCost(c.own)}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

/** The composer's spend, tapped: the window, then the chat's figure with
 *  its sub-chats, then each chat's own, each line opening its chat. */
export function SpendBreakdown({ host, chat, w, spend, error }: { host: string; chat: string; w: SpendWindow; spend?: ChatSpend; error?: string }) {
  const note = spend ? spendNote(spend.all) : "";
  return (
    <>
      <span className="cPopHead">Spend · {windowName(w)}</span>
      <WindowChoice w={w} />
      {!spend && <span className="muted">{error ? `Spend could not be read: ${error}` : "Reading spend…"}</span>}
      {spend && (
        <>
          <span className="spendTotal">
            {spendText(w, spend.all)}
            {spend.chats.length > 1 && <span className="muted"> with sub-chats · {spendCost(spend.own)} its own</span>}
          </span>
          {spend.chats.length > 1 && <ChatLines host={host} root={chat} chats={spend.chats} />}
          {spend.all.mixed && <span className="cPopData">Each currency apart; none is added to another.</span>}
          {note && <span className="cPopData">{note}</span>}
        </>
      )}
    </>
  );
}

const nothingSpent = (w: SpendWindow) =>
  w.kind === "all" ? "Nothing spent yet." : w.kind === "today" ? "Nothing spent today." : w.kind === "days" ? `Nothing spent in the last ${w.days} days.` : `Nothing spent ${windowName(w)}.`;

/** The host's report: the window's total, by context, then ask, then
 *  chat. */
export function SpendReport({ host, w, spend, error }: { host: string; w: SpendWindow; spend?: HostSpend; error?: string }) {
  const sessions = store.useStore((s) => s.sessions);
  if (!spend) return <p className={error ? "err" : "muted"}>{error ? `Spend could not be read: ${error}` : "Reading spend…"}</p>;
  const note = spendNote(spend.total);
  return (
    <div className="spendReport" aria-label="Spend by context">
      <p className="spendTotal">
        <strong>{spendText(w, spend.total)}</strong>
        {note && <span className="muted"> · {note}</span>}
      </p>
      {spend.total.mixed && <p className="muted small">Each currency apart; none is added to another.</p>}
      {spend.contexts.length === 0 && <p className="muted">{nothingSpent(w)}</p>}
      {spend.contexts.map((c) => (
        <section key={c.context} className="spendCtx" aria-label={c.context || "Folder not known"}>
          <p className="spendRow" title={c.context}>
            <strong className="spendName">{c.context ? folderName(c.context) || c.context : "Folder not known"}</strong>
            <span className="spendFig">{spendCost(c.total)}</span>
          </p>
          <ul className="spendList">
            {c.asks.map((a) => (
              <li key={a.root}>
                <button type="button" className="spendLine spendAsk" onClick={() => openChat(host, a.root, { agent: a.agent, cwd: c.context })} title={`Open ${a.root}`}>
                  <span className="spendName">{chatName(sessions, host, a.root, a.title)}</span>
                  <span className="spendFig">{spendCost(a.total)}</span>
                </button>
                {a.chats.length > 1 && <ChatLines host={host} root={a.root} chats={a.chats.filter((x) => x.chat !== a.root || x.own.rounds > 0)} hint={{ agent: a.agent, cwd: c.context }} title={a.title} />}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

/** A chat's spend in the person's window, as words after its usage (the
 *  ⋮ menu's usage line). */
export function SpendLine({ s }: { s: Session }) {
  const w = useSpendWindow();
  const b = useWindowBounds(w);
  const { spend } = useChatSpend(s.host, s.id, b);
  return spend ? <> · {spendText(w, spend.all)}</> : null;
}
