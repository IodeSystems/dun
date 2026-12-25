// The Asks view (docs/asks.md "The Asks view"), chat first (Carl
// 2026-12-22: "let's go back to what WORKS. chat with a context"). On a
// laptop, three regions: the contexts, the context's asks, and the
// selected ask's own chat (the session window's: SessionTile, its
// composer focused) taking the width; the first two columns resize and
// fold (Splitter), and a slim panel on the right holds the ask's plan and
// artifacts (AskPanel), folded at will. Discuss and Open show the item in
// the main pane, "‹ <ask>" back to its chat. On a phone, one column at a
// time: the list, then the ask's chat full screen; its head opens the
// panel; ‹ goes back. The switch to Sessions is at the rail's foot
// (toggle.ts).

import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode, type SyntheticEvent } from "react";
import { pickFolder } from "../FolderPicker";
import { tilde } from "../hosts";
import { SessionTile } from "../tiles/SessionTile";
import { startWords } from "../session";
import * as store from "../store";
import { RefAdderContext, type RefAdder } from "../refs/adder";
import { Splitter } from "../Splitter";
import { AskPanel, chatItemOf, DiscussMain, FocusPane, itemFocus, NeedsBar, skeyOf } from "./AskPane";
import { BoxTime } from "./box";
import { useComposerFocus } from "./focus";
import { addArtifact, contextKey, firstWords, go, newAskIn, startAsk, useAdded, useAsks, useRoute } from "./data";
import { useAsksTrace } from "../model/trace";
import { childName, countsOf, GROUPS, groupOf, needsText, railOf, sameContext, type Ask, type Context, type Item } from "./model";
import { setAsksView } from "./toggle";
import "./asks.css";

/** The words on an ask's row's right: what it needs, else where it stands. */
export function rightOf(a: Ask, now: number): string {
  // What it needs, as the act the row opens on (round 1: "approve" read as a description).
  if (a.state === "needs") return (a.need ? a.need[0].toUpperCase() + a.need.slice(1) : "Open") + " ›";
  // Working or planning: how long; its row's signal says the rest (it said "planning" twice).
  const since = a.updated ? Math.max(0, Math.round((now - a.updated) / 60000)) : -1;
  if (a.state === "working" || a.state === "planning") return since < 0 ? "" : since < 60 ? `${since}m` : since < 1440 ? `${Math.round(since / 60)}h` : "";
  return "done";
}

/** "New ask" in context c, quiet, on the right: a new root session in its folder, its chat (the standard one) open; the first message sent there is the ask. */
export function NewAsk({ c, label = "New ask", rail }: { c: Context | undefined; label?: string; /** The contexts column's, under its context. */ rail?: boolean }) {
  const [busy, setBusy] = useState(false);
  if (!c?.path) return null;
  return (
    <button
      type="button"
      className={"asksLink asksNew" + (rail ? " asksRailNew" : "")}
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        await startAsk(c);
        setBusy(false);
      }}
    >
      {label}
    </button>
  );
}

/** A new ask's chat: the session window's own (SessionTile), with what it is over it. */
export function FreshChat({ skey, c, onBack }: { skey: string; c: Context | undefined; onBack?: () => void }) {
  const home = c ? store.homeOf(c.host) : "";
  return (
    <div className="asksSide asksFresh" aria-label="New ask">
      <p className="asksSideHead">
        {onBack && (
          <button type="button" className="asksBack" onClick={onBack}>
            ‹ All asks
          </button>
        )}
        <span className="asksSideTitle">New ask</span>
        {c && (
          <span className="asksQuiet">
            {" "}
            · {c.title} · {tilde(c.path, home)}
          </span>
        )}
        <ChatStatus skey={skey} />
      </p>
      <FocusedChat skey={skey} statusInHead />
    </div>
  );
}

/** The new ask's row while its first message is not sent: it shows in the list, its chat open. */
function FreshRow({ skey }: { skey: string }) {
  const words = firstWords(store.useStore((s) => s.sessions[skey]));
  if (words) return null;
  return (
    <ul className="asksRows">
      <li>
        <button type="button" className="asksRow on" onClick={() => go({ fresh: skey, ask: "", open: "", discuss: "" })}>
          <span className="asksRowMain">
            <span className="asksRowTitle">New ask</span>
            <span className="asksRowSignal">writing…</span>
          </span>
        </button>
      </li>
    </ul>
  );
}

/** The quiet line of a change not confirmed yet: what was asked, sending; refused, why. */
export function pendingLine(p: NonNullable<Ask["pending"]>): string {
  return p.error ? `Not done: ${p.what} · ${p.error}` : `${p.what[0]?.toUpperCase() ?? ""}${p.what.slice(1)} · sending…`;
}

/**
 * An ask's signal with each stream it started (its Started here, by the
 * name its chat used: "I started fix-login") a link to it, as a resource
 * named in a chat is: the ask opens with the stream beside its chat
 * (docs/notes/stream-children.md, phase c). The rest of the row opens the
 * ask, as before.
 */
export function signalWords(a: Pick<Ask, "key" | "signal" | "children">): ReactNode {
  const text = a.signal ?? "";
  const found: { at: number; name: string; it: Item }[] = [];
  for (const it of a.children ?? []) {
    const name = childName(it);
    const m = name ? new RegExp(`(^|[^\\w-])(${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")})(?![\\w-])`).exec(text) : null;
    if (m) found.push({ at: m.index + m[1].length, name, it });
  }
  if (!found.length) return text;
  found.sort((x, y) => x.at - y.at);
  const out: ReactNode[] = [];
  let i = 0;
  for (const f of found) {
    if (f.at < i) continue; // one name inside another's
    out.push(text.slice(i, f.at));
    const open = (e: SyntheticEvent) => {
      e.stopPropagation();
      e.preventDefault();
      go({ ask: a.key, open: itemFocus(f.it), discuss: "", sheet: false, fresh: "" });
    };
    out.push(
      <span key={f.it.key} role="link" tabIndex={0} className="asksRowRef" title={`Open ${f.name} beside the ask's chat`} onClick={open} onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && open(e)}>
        {f.name}
      </span>,
    );
    i = f.at + f.name.length;
  }
  out.push(text.slice(i));
  return out;
}

/** An ask's row: its title and latest signal; on the right, what it needs. A change not confirmed yet says so in place of the signal; refused, Retry is on the right. */
export function AskRow({ a, tag, now, wrap }: { a: Ask; tag?: string; now: number; /** The phone's: the title and the signal wrap to two lines, not cut off. */ wrap?: boolean }) {
  const on = useRoute().ask === a.key;
  const p = a.pending;
  const failed = !!p?.error;
  const run = a.steps?.find((s) => s.step.boxAt)?.step; // its running step's time against its box (box.tsx)
  return (
    <li className={failed ? "asksRowAct" : undefined}>
      <button type="button" className={"asksRow " + a.state + (wrap ? " wrap" : "") + (on ? " on" : "")} aria-current={on || undefined} onClick={() => go({ ask: a.key, open: "", discuss: "", sheet: false, fresh: "" })}>
        <span className="asksRowMain">
          <span className="asksRowTitle">
            {tag && <span className="asksQuiet">{tag} · </span>}
            {a.title}
          </span>
          {p ? (
            <span className={"asksRowSignal asksPending" + (failed ? " failed" : "")}>{pendingLine(p)}</span>
          ) : (
            (a.signal || run) && (
              <span className={"asksRowSignal" + (a.loading ? " asksPending" : "")}>
                {signalWords(a)}
                <BoxTime s={run} now={now} alone={!a.signal} />
              </span>
            )
          )}
        </span>
        {!failed && <span className={"asksRowNeed " + a.state}>{p ? "" : rightOf(a, now)}</span>}
      </button>
      {failed && p.retry && (
        <button type="button" className="asksLink asksRetry" onClick={p.retry}>
          Retry
        </button>
      )}
    </li>
  );
}

/** Each group's rows in order: by key, the group's ids from GROUPS. */
export type Order = Record<string, string[]>;

/** The rows grouped as they sort now. */
export function orderOf(asks: Ask[]): Order {
  const o: Order = {};
  for (const g of GROUPS) o[g.id] = asks.filter((a) => groupOf(a) === g.id).map((a) => a.key);
  return o;
}

/** The rows where they were (held): an ask stays in its row, with what it
 * says now; one gone is dropped, one new is added at its group's foot. */
export function heldOrder(held: Order, asks: Ask[]): Order {
  const here = new Set(asks.map((a) => a.key));
  const seen = new Set<string>();
  const o: Order = {};
  for (const g of GROUPS) {
    o[g.id] = (held[g.id] ?? []).filter((k) => here.has(k));
    o[g.id].forEach((k) => seen.add(k));
  }
  for (const a of asks) if (!seen.has(a.key)) o[groupOf(a)].push(a.key);
  return o;
}

/** The asks grouped: Needs you, Working, Done (a group with none is not
 * shown). While the pointer or a finger is on the list no row moves: a
 * row says what changed where it is, and the list sorts once the pointer
 * leaves it (Carl 2026-12-23), so a click lands on the row aimed at. */
export function AskGroups({ asks, tagged, empty = "No asks here yet." }: { asks: Ask[]; tagged?: boolean; empty?: string }) {
  const now = Date.now();
  const [held, setHeld] = useState<Order | null>(null);
  const order = held ? heldOrder(held, asks) : orderOf(asks);
  const byKey = new Map(asks.map((a) => [a.key, a]));
  const hold = () => setHeld((h) => h ?? orderOf(asks));
  const release = () => setHeld(null);
  return (
    <div className="asksList" onPointerEnter={hold} onPointerLeave={(e) => e.pointerType !== "touch" && release()} onTouchStart={hold} onTouchEnd={release} onTouchCancel={release}>
      {GROUPS.map((g) => {
        const mine = order[g.id].map((k) => byKey.get(k)!);
        if (!mine.length) return null;
        return (
          <section key={g.id} className="asksGroup" aria-label={g.label}>
            <h3 className="asksLabel">{g.label}</h3>
            <ul className="asksRows">
              {mine.map((a) => (
                <AskRow key={a.key} a={a} now={now} tag={tagged ? a.context?.title ?? "elsewhere" : undefined} wrap={tagged} />
              ))}
            </ul>
          </section>
        );
      })}
      {asks.length === 0 && <p className="asksQuiet">{empty}</p>}
    </div>
  );
}

/** The chat's state in its head while its session is not ready: "starting the agent…" (docs/product.md tenet 9 "Instant"); nothing once it is. */
export function ChatStatus({ skey }: { skey: string }) {
  const words = store.useStore((st) => {
    const s = st.sessions[skey];
    return s ? startWords(s) : undefined;
  });
  if (!words) return null;
  return (
    <span className="asksQuiet" role="status">
      {" "}
      · {words}
    </span>
  );
}

/** A session's chat, the session window's own (SessionTile, its composer), the composer focused once it is there: opening an ask, a new one or a discussion puts the person where they type. */
export function FocusedChat({ skey, discussion, statusInHead }: { skey: string; discussion?: boolean; statusInHead?: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  useComposerFocus(box, skey);
  const held = store.useStore((s) => !!s.sessions[skey]);
  return (
    <div className="chatPane" ref={box}>
      {held ? <SessionTile skey={skey} discussion={discussion} statusInHead={statusInHead} /> : <p className="chatWait muted">Opening its chat…</p>}
    </div>
  );
}

/** The session key of an ask's root, held (attached) so its chat loads. */
function useRootKey(a: Ask | undefined): string {
  const k = a ? skeyOf(a.root) : "";
  useEffect(() => {
    if (a && !store.get().sessions[k]) store.attachSession(a.host, a.root.open.agent, a.root.open.sessionId, a.root.open.cwd);
  }, [k]);
  return k;
}

/** An ask with what the person added to its artifacts (kept on the gateway, data.ts useAdded). */
function useWithAdded(a: Ask | undefined): Ask | undefined {
  const added = useAdded(a);
  return useMemo(() => (a && added.length ? { ...a, items: [...a.items, ...added] } : a), [a, added]);
}

/** "+ artifacts" on the files and links in ask a's chats (refs/adder.ts). */
function useAdder(a: Ask | undefined): RefAdder | null {
  return useMemo(() => {
    if (!a) return null;
    const have = new Set(a.items.map((i) => i.ref ?? ""));
    for (const s of a.steps) for (const i of s.items) if (i.ref) have.add(i.ref);
    return { add: (ref) => void addArtifact(a, ref), has: (ref) => have.has(ref), open: (ref) => go({ open: "item:ref:" + ref, discuss: "", sheet: false }) };
  }, [a]);
}

// The laptop's chats opened from an ask (a stream it started, a helper's
// session), as tabs beside its chat, the resource tabs' way (ResTabs):
// the ask's chat first, then each chat opened, by the ask. They last
// while the desk is open; the route says which one shows.
const chatTabs = new Map<string, string[]>();
const tabSubs = new Set<() => void>();
function setTabs(ask: string, f: (t: string[]) => string[]) {
  chatTabs.set(ask, f(chatTabs.get(ask) ?? []));
  for (const x of tabSubs) x();
}
function useTabs(ask: string): string[] {
  return useSyncExternalStore(
    (f) => (tabSubs.add(f), () => void tabSubs.delete(f)),
    () => chatTabs.get(ask) ?? NO_TABS,
  );
}
const NO_TABS: string[] = [];
/** A test's: forgets every tab. */
export function resetChatTabs() {
  chatTabs.clear();
  for (const x of tabSubs) x();
}

/** The ask's chat and the chats opened from it, as tabs: one opens in the main pane, the ask's chat a click away; × closes one. */
function ChatTabs({ a, cur }: { a: Ask; cur: string }) {
  const tabs = useTabs(a.key);
  const k = useRootKey(a);
  const close = (f: string) => {
    setTabs(a.key, (t) => t.filter((x) => x !== f));
    if (cur === f) go({ open: "" });
  };
  return (
    <div className="resTabs asksTabs" role="tablist" aria-label="This ask's chats">
      <button type="button" role="tab" aria-selected={!cur} className={"resTab" + (!cur ? " on" : "")} onClick={() => go({ open: "", discuss: "" })} title={a.words}>
        <span className="tabName">{a.title}</span>
        <ChatStatus skey={k} />
      </button>
      {tabs.map((f) => {
        const it = chatItemOf(a, f);
        if (!it) return null;
        const name = childName(it);
        return (
          <span key={f} className={"resTab asksTab" + (cur === f ? " on" : "")}>
            <button type="button" role="tab" aria-selected={cur === f} className="asksTabOpen" onClick={() => go({ open: f, discuss: "" })} title={it.title}>
              <span className="tabName">{name}</span>
            </button>
            <button type="button" className="asksTabClose" aria-label={"Close " + name} onClick={() => close(f)}>
              ×
            </button>
          </span>
        );
      })}
    </div>
  );
}

/** The main pane's: the ask's chat, or an item opened or discussed under "‹ <ask>". */
export function AskMain({ a, onPanel, panel, beside }: { a: Ask; onPanel?: () => void; panel?: boolean; /** The laptop's: an item opened shows beside the chat (the panel), the chat stays; a chat opened is a tab beside the ask's (ChatTabs). */ beside?: boolean }) {
  const r = useRoute();
  const k = useRootKey(a);
  const phone = store.useStore((s) => s.phone);
  const back = () => go({ ask: "", open: "", discuss: "", sheet: false });
  const tab = beside && r.open && !r.discuss && chatItemOf(a, r.open) ? r.open : "";
  const tabs = useTabs(a.key);
  useEffect(() => {
    if (tab && !tabs.includes(tab)) setTabs(a.key, (t) => [...t, tab]);
  }, [tab, a.key]);
  const open = beside && !tab ? "" : r.open;
  const sub = r.discuss || open;
  const tabbed = beside && !r.discuss && (!!tab || tabs.some((f) => chatItemOf(a, f)));
  return (
    <div className="asksAskMain">
      <div className="asksHeadLine">
        {tabbed && <ChatTabs a={a} cur={tab} />}
        {tabbed ? null : phone && !sub && (
          <button type="button" className="asksBack" onClick={back}>
            ‹ All asks
          </button>
        )}
        {tabbed ? null : sub ? (
          <button type="button" className="asksBack asksCrumb" onClick={() => go({ open: "", discuss: "" })} title="Back to the ask's chat">
            ‹ {a.title}
          </button>
        ) : (
          <h1 className="asksAskTitle" title={a.words}>
            {!phone && a.context && <span className="asksQuiet">{a.context.title} · </span>}
            {a.title}
            <ChatStatus skey={k} />
          </h1>
        )}
        <span className="grow" />
        {onPanel && (
          <button type="button" className="asksLink asksPanelToggle" aria-expanded={!!panel} onClick={onPanel}>
            {phone ? "Plan & artifacts ›" : panel || (beside && r.open && !tab) ? "Hide plan" : "Plan & artifacts"}
          </button>
        )}
      </div>
      {r.discuss ? (
        <DiscussMain key={r.discuss} a={a} f={r.discuss} />
      ) : open ? (
        <div className="asksOpenItem">
          <FocusPane a={a} focus={open} />
        </div>
      ) : (
        <>
          <NeedsBar a={a} />
          <FocusedChat skey={k} statusInHead />
        </>
      )}
    </div>
  );
}

// ---- the columns' widths, kept in this browser

interface Cols {
  ctx: number;
  ctxOpen: boolean;
  list: number;
  listOpen: boolean;
  panel: boolean;
}
const COLS_KEY = "dun-acp.asksCols";
export const COLS: Cols = { ctx: 200, ctxOpen: true, list: 300, listOpen: true, panel: true };
function readCols(): Cols {
  try {
    return { ...COLS, ...JSON.parse(localStorage.getItem(COLS_KEY) ?? "{}") };
  } catch {
    return COLS;
  }
}
function useCols(): [Cols, (c: Partial<Cols>) => void] {
  const [c, setC] = useState(readCols);
  return [
    c,
    (x) =>
      setC((was) => {
        const next = { ...was, ...x };
        try {
          localStorage.setItem(COLS_KEY, JSON.stringify(next));
        } catch {
          /* a browser that keeps nothing: kept for the page */
        }
        return next;
      }),
  ];
}

export function AsksView() {
  const phone = store.useStore((s) => s.phone);
  const { contexts, asks } = useAsks();
  useAsksTrace(asks); // a measurement's (model/trace.ts): nothing unless asked
  if (phone) return <AsksPhone contexts={contexts} asks={asks} />;
  return <AsksDesk contexts={contexts} asks={asks} />;
}

function AsksDesk({ contexts, asks }: { contexts: Context[]; asks: Ask[] }) {
  const r = useRoute();
  const self = store.useStore((s) => s.host);
  const [cols, setCols] = useCols();
  const ctxEl = useRef<HTMLElement>(null);
  const listEl = useRef<HTMLElement>(null);
  const rail = useMemo(() => railOf(contexts, asks, self), [contexts, asks, self]);
  const cur = rail.find((c) => contextKey(c) === r.context) ?? rail[0];
  useFreshListed(asks);
  const open = useWithAdded(r.ask ? asks.find((a) => a.key === r.ask) : undefined);
  const adder = useAdder(open);
  const mine = cur ? asks.filter((a) => sameContext(a.context, cur)) : [];
  const home = cur ? store.homeOf(cur.host) : "";
  const max = Math.max(260, Math.round(innerWidth * 0.3));
  return (
    <div className="asksDesk" style={{ "--ctxW": cols.ctx + "px", "--listW": cols.list + "px" } as React.CSSProperties}>
      {cols.ctxOpen && (
        <nav className="asksRail" ref={ctxEl} aria-label="Contexts">
          <p className="asksLabel">Contexts</p>
          <ul className="asksRows">
            {rail.map((c) => {
              const n = countsOf(asks, c);
              const on = cur && contextKey(c) === contextKey(cur);
              return (
                <li key={contextKey(c)}>
                  <button type="button" className={"asksCtx" + (on ? " on" : "")} aria-current={on || undefined} onClick={() => go({ context: contextKey(c) })}>
                    <span className="asksCtxName">{c.title}</span>
                    <span className="asksCtxCount">
                      {n.needs > 0 && <span className="asksNeeds">{needsText(n.needs)}</span>}
                      {n.needs > 0 && n.working > 0 && " · "}
                      {n.working > 0 && <span>{n.working} working</span>}
                    </span>
                  </button>
                  {on && <NewAsk c={c} label="+ New ask" rail />}
                </li>
              );
            })}
          </ul>
          <button type="button" className="asksAdd" onClick={() => pickFolder({ host: cur?.host ?? self, mark: true, onMarked: (dir) => go({ context: (cur?.host ?? self) + "\n" + dir, ask: "", open: "", discuss: "", fresh: "" }) })}>
            + Add a folder
          </button>
          <span className="grow" />
          <ViewSwitch />
        </nav>
      )}
      <Splitter name="Contexts" width={cols.ctx} open={cols.ctxOpen} min={140} max={max} initial={COLS.ctx} column={() => ctxEl.current} cssVar="--ctxW" onChange={(v) => setCols({ ctx: v.width, ctxOpen: v.open })} />
      {cols.listOpen && (
        <section className="asksList" ref={listEl} aria-label={cur ? cur.title + " asks" : "Asks"}>
          <div className="asksHeadLine">
            <h2 className="asksListTitle" title={cur?.path ? tilde(cur.path, home) : undefined}>
              {cur?.title ?? "Asks"}
            </h2>
            <span className="grow" />
            {!cols.ctxOpen && <NewAsk c={cur} /> /* the contexts column's, under its context; here while that column is folded */}
          </div>
          {!cur && <p className="asksQuiet">No folders yet: add one to ask in it.</p>}
          {r.fresh && freshIn(r.fresh, cur) && <FreshRow skey={r.fresh} />}
          <AskGroups asks={mine} />
        </section>
      )}
      <Splitter name="Asks" width={cols.list} open={cols.listOpen} min={200} max={max} initial={COLS.list} column={() => listEl.current} cssVar="--listW" onChange={(v) => setCols({ list: v.width, listOpen: v.open })} />
      <main className="asksMain" aria-label="Chat">
        {open ? (
          <RefAdderContext.Provider value={adder}>
            <AskMain a={open} beside panel={cols.panel} onPanel={() => (r.open && !chatItemOf(open, r.open) ? go({ open: "" }) : setCols({ panel: !cols.panel }))} />
          </RefAdderContext.Provider>
        ) : r.fresh ? (
          <FreshChat skey={r.fresh} c={contexts.find((c) => freshIn(r.fresh!, c)) ?? cur} />
        ) : (
          <div className="asksEmpty">
            <p className="asksQuiet">{mine.length ? "Pick an ask to open its chat, or start one." : "Nothing asked here yet."}</p>
            <NewAsk c={cur} />
          </div>
        )}
      </main>
      {open && ((r.open && !chatItemOf(open, r.open)) || r.discuss) ? (
        // an item opened: beside the chat, wider, the chat kept (Carl 2026-12-22: no way to chat with it);
        // an item discussed: beside its discussion, so its edits show as they land
        <aside className="asksPanel asksBeside" aria-label="Open beside the chat">
          <button type="button" className="asksBack asksCrumb" onClick={() => go({ open: "", discuss: "" })}>
            ‹ Plan & artifacts
          </button>
          <FocusPane a={open} focus={r.open || r.discuss} />
        </aside>
      ) : (
        open &&
        cols.panel && (
          <aside className="asksPanel" aria-label="The ask beside its chat">
            <AskPanel a={open} />
          </aside>
        )
      )}
    </div>
  );
}

/** A new ask, once its first message is sent and it is an ask of the list: opened as one (its chat the same session's), so it has its title, its plan and its row selected. */
function useFreshListed(asks: Ask[]) {
  const r = useRoute();
  const listed = r.fresh ? asks.find((a) => skeyOf(a.root) === r.fresh && !!a.words) : undefined; // once asked
  useEffect(() => {
    if (listed) go({ ask: listed.key, fresh: "", open: "", discuss: "" });
  }, [listed?.key]);
}

/** The switch to the other view: Sessions (every session and window, as before). */
function ViewSwitch() {
  return (
    <button type="button" className="asksSwitch" onClick={() => setAsksView(false)} title="Switch to Sessions: every session in its window">
      Sessions
    </button>
  );
}

/** The phone's: one column at a time: the list across the contexts, then an ask's chat full screen, its head opening the plan and artifacts. */
function AsksPhone({ contexts, asks }: { contexts: Context[]; asks: Ask[] }) {
  const r = useRoute();
  const [picking, setPicking] = useState(false);
  useFreshListed(asks);
  const open = useWithAdded(r.ask ? asks.find((a) => a.key === r.ask) : undefined);
  const adder = useAdder(open);
  const need = asks.filter((a) => a.state === "needs").length;
  const back = () => go({ ask: "", open: "", discuss: "", sheet: false, fresh: "" });
  const self = store.useStore((s) => s.host);
  const here = newAskIn(contexts, self);
  if (r.fresh && !open) return <div className="asksPhone asksPhoneChat"><FreshChat skey={r.fresh} c={contexts.find((c) => freshIn(r.fresh!, c))} onBack={back} /></div>;
  if (open && r.sheet)
    return (
      <div className="asksPhone" aria-label="The ask beside its chat">
        <div className="asksHeadLine">
          <button type="button" className="asksBack asksCrumb" onClick={() => go({ sheet: false })}>
            ‹ {open.title}
          </button>
        </div>
        <AskPanel a={open} onPick={() => go({ sheet: false })} />
      </div>
    );
  if (open)
    return (
      <div className="asksPhone asksPhoneChat">
        <RefAdderContext.Provider value={adder}>
          <AskMain a={open} onPanel={() => go({ sheet: true })} />
        </RefAdderContext.Provider>
      </div>
    );
  return (
    <div className="asksPhone">
      <div className="asksPhoneHead">
        <h1 className="asksTitle">Asks</h1>
        {need > 0 && <span className="asksNeeds">{needsText(need)}</span>}
        <span className="grow" />
        {/* New ask starts in the folder last asked in; the folder is one tap away to change */}
        <NewAsk c={here} />
        {contexts.length > 1 && here && (
          <button type="button" className="asksLink asksIn" aria-expanded={picking} onClick={() => setPicking(!picking)}>
            in {here.title} ▾
          </button>
        )}
        <ViewSwitch />
      </div>
      {picking && (
        <ul className="asksRows" aria-label="New ask in">
          {contexts.map((x) => (
            <li key={contextKey(x)} onClick={() => setPicking(false)}>
              <NewAsk c={x} label={x.title} />
            </li>
          ))}
        </ul>
      )}
      <AskGroups asks={asks} tagged empty={contexts.length ? `No asks yet in ${listOf(contexts.map((c) => c.title))}.` : "No folders yet: add one in Sessions to ask in it."} />
    </div>
  );
}

/** "a", "a or b", "a, b or c". */
const listOf = (xs: string[]) => (xs.length < 2 ? xs.join("") : xs.slice(0, -1).join(", ") + " or " + xs[xs.length - 1]);

/** Whether new ask key's session started in context c's folder. */
function freshIn(key: string, c: Context | undefined): boolean {
  const s = store.get().sessions[key];
  return !!c && !!s && s.host === c.host && s.cwd === c.path;
}
