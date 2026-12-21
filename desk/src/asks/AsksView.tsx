// The Asks view (docs/asks.md "The Asks view"; the mockups 1-asks, 2-ask,
// 5-phone): contexts, each with its asks. On a laptop: the contexts on the
// left (each with "N need you" and how many work), the context's asks
// (one line to ask, then Needs you, Working, Done), or one ask open. On a
// phone (AsksPhone): one list across the contexts, needs you first. The
// switch back to the desk is at the rail's foot (toggle.ts).

import { useEffect, useMemo, useState } from "react";
import { pickFolder } from "../FolderPicker";
import { sessionKey, tilde } from "../hosts";
import { MessageBox } from "../forms/MessageBox";
import * as store from "../store";
import { AskPlan, FocusPane, HowItWent } from "./AskPane";
import { contextKey, go, startAsk, useAsks, useRoute } from "./data";
import { countsOf, GROUPS, groupOf, needsText, railOf, sameContext, type Ask, type Context } from "./model";
import { setAsksView } from "./toggle";
import "./asks.css";

/** The words on an ask's row's right: what it needs, else where it stands. */
export function rightOf(a: Ask, now: number): string {
  if (a.state === "needs") return a.need || "needs you";
  const since = a.updated ? Math.max(0, Math.round((now - a.updated) / 60000)) : -1;
  const t = since < 0 ? "" : since < 60 ? ` · ${since}m` : since < 1440 ? ` · ${Math.round(since / 60)}h` : "";
  if (a.state === "working") return "working" + t;
  if (a.state === "planning") return "planning" + t;
  return "done";
}

/** One line to ask something in context c: a new root session in its folder, with these words first. */
export function AskLine({ c, label, onStarted }: { c: Context | undefined; label?: string; onStarted?: (key: string) => void }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const phone = store.useStore((s) => s.phone);
  if (!c?.path) return null;
  const send = async (v: string) => {
    if (!v.trim() || busy) return;
    setBusy(true);
    const k = await startAsk(c, v);
    setBusy(false);
    if (k) {
      setText("");
      onStarted?.(k);
    }
  };
  const ph = label ?? `Ask ${c.title} for something…`;
  return (
    <div className="asksLine">
      <MessageBox rows={1} value={text} onChange={setText} onSend={(v) => void send(v)} placeholder={ph} aria-label={ph} disabled={busy} />
      {(phone || text.trim()) && (
        <button type="button" className="asksGo" onClick={() => void send(text)} disabled={busy || !text.trim()}>
          Ask
        </button>
      )}
    </div>
  );
}

/** An ask's row: its title and latest signal; on the right, what it needs. */
export function AskRow({ a, tag, now }: { a: Ask; tag?: string; now: number }) {
  return (
    <li>
      <button type="button" className={"asksRow " + a.state} onClick={() => go({ ask: a.key, focus: "", chat: false })}>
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
export function AskGroups({ asks, tagged }: { asks: Ask[]; tagged?: boolean }) {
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
                <AskRow key={a.key} a={a} now={now} tag={tagged ? a.context?.title ?? "elsewhere" : undefined} />
              ))}
            </ul>
          </section>
        );
      })}
      {asks.length === 0 && <p className="asksQuiet">No asks here yet.</p>}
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
                <button type="button" className={"asksCtx" + (on ? " on" : "")} aria-current={on || undefined} onClick={() => go({ context: contextKey(c), ask: "", focus: "", chat: false })}>
                  <span className="asksCtxName">{c.title}</span>
                  <span className="asksCtxCount">
                    {n.needs > 0 && <span className="asksNeeds">{needsText(n.needs)}</span>}
                    {n.needs > 0 && n.working > 0 && " · "}
                    {n.working > 0 && <span title="working">{n.working}</span>}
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
        <main className="asksMain" aria-label={cur ? cur.title + " asks" : "Asks"}>
          {cur && (
            <h1 className="asksTitle">
              {cur.title} {cur.path && <span className="asksQuiet">{tilde(cur.path, home)}</span>}
            </h1>
          )}
          {!cur && <p className="asksQuiet">No folders yet: add one to ask in it.</p>}
          <AskLine c={cur} />
          <AskGroups asks={mine} />
        </main>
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
        <button type="button" className="asksBack" onClick={() => go({ ask: "", focus: "", chat: false })}>
          ‹ {a.context?.title ?? "Other folders"}
        </button>
        <h1 className="asksAskTitle">{a.title}</h1>
        <AskPlan a={a} focus={r.focus} onFocus={(f) => go({ focus: f, chat: false })} />
      </aside>
      <main className="asksRight" aria-label="In focus">
        {r.chat ? <HowItWent a={a} /> : <FocusPane a={a} focus={r.focus} />}
      </main>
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

/** The phone's: one list across the contexts, each row tagged with its context; an ask opens with its focus item first. */
function AsksPhone({ contexts, asks }: { contexts: Context[]; asks: Ask[] }) {
  const r = useRoute();
  const [ctx, setCtx] = useState("");
  const [picking, setPicking] = useState(false);
  const open = r.ask ? asks.find((a) => a.key === r.ask) : undefined;
  useRunners(open);
  const need = asks.filter((a) => a.state === "needs").length;
  const c = contexts.find((x) => contextKey(x) === ctx) ?? contexts[0];
  if (open)
    return (
      <div className="asksPhone">
        <button type="button" className="asksBack" onClick={() => go({ ask: "", focus: "", chat: false })}>
          ‹ All asks
        </button>
        <h1 className="asksAskTitle">
          <span className="asksQuiet">{open.context?.title ?? "elsewhere"} · </span>
          {open.title}
        </h1>
        {r.chat ? <HowItWent a={open} /> : <FocusPane a={open} focus={r.focus} />}
        <AskPlan a={open} focus={r.focus} onFocus={(f) => go({ focus: f, chat: false })} />
      </div>
    );
  return (
    <div className="asksPhone">
      <div className="asksPhoneHead">
        <h1 className="asksTitle">All contexts</h1>
        {need > 0 && <span className="asksNeeds">{needsText(need)}</span>}
        <span className="grow" />
        <button type="button" className="asksSwitch" onClick={() => setAsksView(false)}>
          Desk view
        </button>
      </div>
      <div className="asksPhoneAsk">
        <AskLine c={c} label={c ? `Ask in ${c.title}…` : undefined} />
        {contexts.length > 1 && c && (
          <button type="button" className="asksIn" aria-expanded={picking} onClick={() => setPicking(!picking)}>
            in {c.title} ▾
          </button>
        )}
        {picking && (
          <ul className="asksRows" aria-label="Ask in">
            {contexts.map((x) => (
              <li key={contextKey(x)}>
                <button
                  type="button"
                  className={"asksCtx" + (c && contextKey(x) === contextKey(c) ? " on" : "")}
                  onClick={() => {
                    setCtx(contextKey(x));
                    setPicking(false);
                  }}
                >
                  {x.title}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      <AskGroups asks={asks} tagged />
    </div>
  );
}
