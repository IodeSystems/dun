// The Asks view (docs/asks.md "The Asks view"; the mockups 1-asks, 2-ask,
// 5-phone): contexts, each with its asks. On a laptop: the contexts on the
// left (each with "N need you" and how many work), the context's asks
// (one line to ask, then Needs you, Working, Done), or one ask open. On a
// phone (AsksPhone): one list across the contexts, needs you first. The
// switch back to the desk is at the rail's foot (toggle.ts).

import { useEffect, useMemo, useState } from "react";
import { pickFolder } from "../FolderPicker";
import { sessionKey, tilde } from "../hosts";
import { SessionTile } from "../tiles/SessionTile";
import * as store from "../store";
import { AskPlan, DiscussPane, DiscussPeek, FocusPane, HowItWent, ItemFoot, ItemSwitch } from "./AskPane";
import { contextKey, firstWords, go, newAskIn, startAsk, useAsks, useRoute } from "./data";
import { countsOf, GROUPS, groupOf, needsText, railOf, sameContext, type Ask, type Context } from "./model";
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
export function NewAsk({ c, label = "New ask" }: { c: Context | undefined; label?: string }) {
  const [busy, setBusy] = useState(false);
  if (!c?.path) return null;
  return (
    <button
      type="button"
      className="asksLink asksNew"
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
      </p>
      <div className="chatPane">
        <SessionTile skey={skey} />
      </div>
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
        <button type="button" className="asksRow on" onClick={() => go({ fresh: skey, ask: "" })}>
          <span className="asksRowMain">
            <span className="asksRowTitle">New ask</span>
            <span className="asksRowSignal">writing…</span>
          </span>
        </button>
      </li>
    </ul>
  );
}

/** An ask's row: its title and latest signal; on the right, what it needs. */
export function AskRow({ a, tag, now, wrap }: { a: Ask; tag?: string; now: number; /** The phone's: the title and the signal wrap to two lines, not cut off. */ wrap?: boolean }) {
  return (
    <li>
      <button type="button" className={"asksRow " + a.state + (wrap ? " wrap" : "")} onClick={() => go({ ask: a.key, focus: "", chat: false })}>
        <span className="asksRowMain">
          <span className="asksRowTitle">
            {tag && <span className="asksQuiet">{tag} · </span>}
            {a.title}
          </span>
          {a.signal && <span className="asksRowSignal">{a.signal}</span>}
        </span>
        <span className={"asksRowNeed " + a.state}>{rightOf(a, now)}</span>
      </button>
    </li>
  );
}

/** The asks grouped: Needs you, Working, Done (a group with none is not shown). */
export function AskGroups({ asks, tagged, empty = "No asks here yet." }: { asks: Ask[]; tagged?: boolean; empty?: string }) {
  const now = Date.now();
  return (
    <>
      {GROUPS.map((g) => {
        const mine = asks.filter((a) => groupOf(a) === g.id);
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
    </>
  );
}

export function AsksView() {
  const phone = store.useStore((s) => s.phone);
  const { contexts, asks } = useAsks(true);
  if (phone) return <AsksPhone contexts={contexts} asks={asks} />;
  return <AsksDesk contexts={contexts} asks={asks} />;
}

function AsksDesk({ contexts, asks }: { contexts: Context[]; asks: Ask[] }) {
  const r = useRoute();
  const self = store.useStore((s) => s.host);
  const rail = useMemo(() => railOf(contexts, asks, self), [contexts, asks, self]);
  const cur = rail.find((c) => contextKey(c) === r.context) ?? rail[0];
  const open = r.ask ? asks.find((a) => a.key === r.ask) : undefined;
  const mine = cur ? asks.filter((a) => sameContext(a.context, cur)) : [];
  const home = cur ? store.homeOf(cur.host) : "";
  return (
    <div className="asksDesk">
      <nav className="asksRail" aria-label="Contexts">
        <p className="asksLabel">Contexts</p>
        <ul className="asksRows">
          {rail.map((c) => {
            const n = countsOf(asks, c);
            const on = cur && contextKey(c) === contextKey(cur);
            return (
              <li key={contextKey(c)}>
                <button type="button" className={"asksCtx" + (on ? " on" : "")} aria-current={on || undefined} onClick={() => go({ context: contextKey(c), ask: "", focus: "", chat: false, discuss: false })}>
                  <span className="asksCtxName">{c.title}</span>
                  <span className="asksCtxCount">
                    {n.needs > 0 && <span className="asksNeeds">{needsText(n.needs)}</span>}
                    {n.needs > 0 && n.working > 0 && " · "}
                    {n.working > 0 && <span>{n.working} working</span>}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
        <button type="button" className="asksAdd" onClick={() => pickFolder({ host: cur?.host ?? self, mark: true })}>
          + Add a folder
        </button>
        <span className="grow" />
        <button type="button" className="asksSwitch" onClick={() => setAsksView(false)} title="Back to the desk: sessions and windows">
          Desk view
        </button>
      </nav>
      {open ? (
        <AskOpen a={open} />
      ) : (
        <>
          <main className="asksMain" aria-label={cur ? cur.title + " asks" : "Asks"}>
            {cur && (
              <h1 className="asksTitle">
                {cur.title} {cur.path && <span className="asksQuiet">{tilde(cur.path, home)}</span>}
                <span className="grow" />
                <NewAsk c={cur} />
              </h1>
            )}
            {!cur && <p className="asksQuiet">No folders yet: add one to ask in it.</p>}
            {r.fresh && freshIn(r.fresh, cur) && <FreshRow skey={r.fresh} />}
            <AskGroups asks={mine} />
          </main>
          {r.fresh && <FreshChat skey={r.fresh} c={contexts.find((c) => freshIn(r.fresh!, c)) ?? cur} />}
        </>
      )}
    </div>
  );
}

function AskOpen({ a }: { a: Ask }) {
  const r = useRoute();
  useRunners(a);
  return (
    <div className="asksOpen">
      <aside className="asksLeft" aria-label="The ask">
        <button type="button" className="asksBack" onClick={() => go({ ask: "", focus: "", chat: false, discuss: false })}>
          ‹ {a.context?.title ?? "Other folders"}
        </button>
        <h1 className="asksAskTitle">{a.title}</h1>
        <AskPlan a={a} focus={r.focus} onFocus={(f) => go({ focus: f, chat: false, discuss: false })} />
      </aside>
      <main className="asksRight" aria-label="In focus">
        {r.chat ? <HowItWent a={a} /> : <FocusPane a={a} focus={r.focus} beside />}
      </main>
      {r.discuss && !r.chat && <DiscussPane a={a} focus={r.focus} onClose={() => go({ discuss: false })} />}
    </div>
  );
}

/** Holds the sessions that run the ask's steps (its sub-agents, its owners), so the files and links their chats name are listed under their steps. */
function useRunners(a: Ask | undefined) {
  const keys = (a?.steps ?? []).flatMap((s) => (s.runner.node && s.runner.node !== a?.root ? [s.runner.node] : [])).slice(0, 6);
  const sig = keys.map((n) => n.id).join(" ");
  useEffect(() => {
    for (const n of keys) if (!store.get().sessions[sessionKey(n.host, n.open.agent, n.open.sessionId)]) store.attachSession(n.host, n.open.agent, n.open.sessionId, n.open.cwd);
  }, [sig]);
}

/** The phone's: one list across the contexts, each row tagged with its context; an ask opens with its focus item first, Preview | Discuss over it; a new ask is the standard chat, full screen. */
function AsksPhone({ contexts, asks }: { contexts: Context[]; asks: Ask[] }) {
  const r = useRoute();
  const [picking, setPicking] = useState(false);
  const open = r.ask ? asks.find((a) => a.key === r.ask) : undefined;
  useRunners(open);
  const need = asks.filter((a) => a.state === "needs").length;
  const back = () => go({ ask: "", focus: "", chat: false, discuss: false, fresh: "" });
  const self = store.useStore((s) => s.host);
  const here = newAskIn(contexts, self);
  if (r.fresh && !open) return <div className="asksPhone asksPhoneChat"><FreshChat skey={r.fresh} c={contexts.find((c) => freshIn(r.fresh!, c))} onBack={back} /></div>;
  if (open)
    return (
      <div className={"asksPhone" + (r.discuss ? " asksPhoneChat" : "")}>
        <button type="button" className="asksBack" onClick={back}>
          ‹ All asks
        </button>
        <h1 className="asksAskTitle">
          <span className="asksQuiet">{open.context?.title ?? "elsewhere"} · </span>
          {open.title}
        </h1>
        <ItemSwitch a={open} focus={r.focus} />
        {r.discuss ? (
          <DiscussPane a={open} focus={r.focus} />
        ) : (
          <>
            {r.chat ? <HowItWent a={open} /> : <FocusPane a={open} focus={r.focus} />}
            <DiscussPeek a={open} focus={r.focus} />
            <ItemFoot a={open} focus={r.focus} />
            <AskPlan a={open} focus={r.focus} onFocus={(f) => go({ focus: f, chat: false, discuss: false })} />
          </>
        )}
      </div>
    );
  return (
    <div className="asksPhone">
      <div className="asksPhoneHead">
        <h1 className="asksTitle">All contexts</h1>
        {need > 0 && <span className="asksNeeds">{needsText(need)}</span>}
        <span className="grow" />
        {/* New ask starts in the folder last asked in; the folder is one tap away to change */}
        <NewAsk c={here} />
        {contexts.length > 1 && here && (
          <button type="button" className="asksLink asksIn" aria-expanded={picking} onClick={() => setPicking(!picking)}>
            in {here.title} ▾
          </button>
        )}
        <button type="button" className="asksSwitch" onClick={() => setAsksView(false)}>
          Desk view
        </button>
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
      <AskGroups asks={asks} tagged empty={contexts.length ? `No asks yet in ${listOf(contexts.map((c) => c.title))}.` : "No folders yet: add one on the desk to ask in it."} />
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
