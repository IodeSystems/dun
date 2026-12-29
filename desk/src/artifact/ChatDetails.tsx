// The chat's details (docs/product.md "Title bar, right" and "The chat's
// panel"; Carl 2026-12-26: "a left drawer for nav, and a right drawer for
// chat details that open other windows for those resources"; it replaced
// the "In this chat" row, docs/decisions.md "The chat's details drawer").
// Behind one button at the right of the chat's title bar (DetailsButton): on
// a phone a drawer from the right (DetailsDrawer), on a desktop a panel
// beside the chat that stays open (App.tsx Tile). Top to bottom, each group
// with its count, folded below its first few, a search once it has more than
// eight:
// - Needs you: the chat's questions and proposals waiting, the same items as
//   Waiting on you's (ChatAsks.tsx useChatNeeds), Review or Answer at the right;
// - the plan, its row opening it;
// - Resources: only what the person opened from this chat (opened.ts), newest
//   first, each opening as a tab (store.openResource), a quiet Remove;
// - Sub-agents and jobs: what the chat started, each opening its window;
// - Favorites: the chats favorited to this one;
// - Options: its folder in full, rename, pin to the side bar, favorite in its parent.
// Rows never move under the pointer: the order is when each was first
// opened, and a removed row stays in place as "Removed · Undo" while the
// details show.

import { useEffect, useMemo, useState } from "react";
import { AskLayer, askSafe } from "../asklayer";
import { openBug } from "../debug/BugDialog";
import { sessionKey, sessionName } from "../hosts";
import { useChain } from "../model/chain";
import { activityWords } from "../nav/asktree";
import { addFavorite, isFavorite, loadFavorites, removeFavorite, useFavorites } from "../nav/favorites";
import { navModel, navName, type NavSession } from "../nav/model";
import { openNav } from "../nav/SideNav";
import { dundIds } from "../nav/tree";
import { subOf } from "../address";
import { loadPinned, togglePin, usePinned, isPinned } from "../pinned";
import { openWaiting, useChatNeeds } from "../plans/ChatAsks";
import { usePlans } from "../plans/plans";
import { renameSession, useLogged } from "../recent";
import * as store from "../store";
import { forgetOpened, loadOpened, resOf, restoreOpened, useOpened, type Opened } from "./opened";
import { askName, baseName, jobName } from "./res";
import "./details.css";

/** How many rows a group shows before "N more", and how many it holds before it has a search. */
export const FIRST = 4;
export const SEARCH_AT = 8;

/** The section of the pins (pinned.ts) that holds the chats favorited to chat skey. */
export const favSection = (skey: string) => "chatfav:" + skey;

/** A pinned chat's key in a favorites section: its session key and its folder. */
const favPinKey = (skey: string, cwd: string) => skey + "\n" + cwd;

interface Row {
  key: string;
  text: string;
  /** A quiet word after it: a kind, a state, a folder. */
  meta?: string;
  title?: string;
  open?: () => void;
  /** The act at the right (Review, Answer), else the row itself opens. */
  act?: string;
  remove?: () => void;
  /** Removed while the details show: "Removed · Undo" in its place. */
  undo?: () => void;
  needs?: boolean;
}

/** What chat skey's details hold, for the panel and its button's count. */
export function useDetails(skey: string) {
  const st = store.useStore((x) => x);
  const s = st.sessions[skey];
  const needs = useChatNeeds(skey);
  const opened = useOpened(skey);
  const plans = usePlans({ hosts: st.hosts });
  const logged = useLogged(st);
  const subs = useMemo(
    () =>
      askSafe(
        "details: its sub-agents",
        () => {
          if (!s) return [] as NavSession[];
          const m = navModel(st, logged);
          const self = m.every.find((n) => n.key === skey);
          const ids = dundIds(self ?? { key: skey, s, l: undefined }, plans.plans);
          return m.every.filter((n) => n.key !== skey && !!n.parent && n.s.host === s.host && ids.has(n.parent));
        },
        [] as NavSession[],
      ),
    [st.sessions, st.hosts, logged, plans.plans, skey], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const plan = s ? plans.plans.find((p) => p.host === s.host && (p.sessionId === s.id || p.session === s.id)) : undefined;
  const jobs = s?.jobs ?? [];
  return { s, needs, opened, subs, jobs, plan, count: needs.length + opened.length + subs.length + jobs.length };
}

/** The title bar's one button: a quiet count of what the details hold, the wait colour's dot when something needs the person. */
export function DetailsButton({ skey, open, onClick, className = "" }: { skey: string; open: boolean; onClick: () => void; className?: string }) {
  const d = useDetails(skey);
  const needs = d.needs.length;
  return (
    <button
      type="button"
      className={"detailsBtn " + className + (open ? " on" : "")}
      aria-label={"This chat's details" + (needs ? `: ${needs} need you` : d.count ? `: ${d.count}` : "")}
      aria-expanded={open}
      title="This chat's details: what needs you, its plan, what you opened from it, what it started, its options"
      onClick={onClick}
    >
      <IconDetails />
      {d.count > 0 && <span className="detailsN">{d.count}</span>}
      {needs > 0 && <span className="detailsDot" aria-hidden="true" />}
    </button>
  );
}

/** The details themselves: the drawer's and the panel's body. onDone: after a row opens something (the phone's drawer closes). */
export function ChatDetails({ skey, onDone, onClose, phone }: { skey: string; onDone?: () => void; onClose?: () => void; phone?: boolean }) {
  const d = useDetails(skey);
  const { s } = d;
  useEffect(() => void loadOpened(), [skey]);
  useEffect(() => void loadPinned(), []);
  useEffect(() => void loadFavorites(), []);
  // A removed row stays where it was, "Removed · Undo", while the details show.
  const [ghosts, setGhosts] = useState<Opened[]>([]);
  useEffect(() => setGhosts([]), [skey]);
  const how = phone ? "tab" : "new";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  if (!s) return null;

  // Its own proposal or question opens as its tab, as the side bar's Needs you does (and is listed under Resources then); a sub-agent's, or a step's, opens Waiting on you at it.
  const needRows: Row[] = d.needs.map((n) => {
    const a = n.ask;
    const open = a && !n.who ? () => store.openResource(skey, { key: "ask:" + a.id, kind: a.kind === "approve" ? "proposal" : "question", name: askName(a), ask: a }) : () => openWaiting(skey, n.key);
    return { key: n.key, text: n.what || "A question", meta: n.who || undefined, act: n.act, needs: true, open: done(open) };
  });

  const listed = new Set(d.opened.map((o) => o.key));
  const res = [...d.opened, ...ghosts.filter((g) => !listed.has(g.key))].sort((a, b) => (b.at ?? "").localeCompare(a.at ?? ""));
  const resRows: Row[] = res.map((o) => {
    const r = resOf(o);
    const gone = !listed.has(o.key);
    const dir = r.path ? baseName(r.path.slice(0, r.path.length - baseName(r.path).length).replace(/\/+$/, "")) : "";
    return {
      key: o.key,
      text: r.name,
      meta: r.kind === "file" ? dir || undefined : r.kind,
      title: r.path ?? r.name,
      open: done(() => store.openResource(skey, r)),
      ...(gone
        ? { undo: () => void restoreOpened(o).then(() => setGhosts((g) => g.filter((x) => x.key !== o.key))) }
        : {
            remove: () => {
              setGhosts((g) => [...g.filter((x) => x.key !== o.key), o]);
              void forgetOpened(skey, o.key);
            },
          }),
    };
  });

  const workRows: Row[] = [
    ...d.subs.map((n) => ({ key: "sub:" + n.key, text: navName(n), meta: activityWords[n.activity], needs: n.activity === "waiting", open: done(() => openNav(n, how)) })),
    ...d.jobs.map((j) => {
      const r = { key: `job:${j.owner}:${j.id}`, kind: "job" as const, name: jobName(j), job: j };
      return { key: r.key, text: r.name, title: j.cmd, meta: j.state, open: done(() => store.openResource(skey, r, false)) };
    }),
  ];

  const plan = d.plan;
  const planSteps = s.plan ?? [];
  const planRow: Row | undefined = plan
    ? { key: "plan", text: plan.goal || "Its plan", meta: `${plan.closed} of ${plan.total} done`, open: done(() => store.openPlans({ host: plan.host, session: plan.session }, how)) }
    : undefined;

  return (
    <aside className={"chatDetails" + (phone ? " cdPhone" : "")} aria-label="This chat's details">
      <div className="cdHead">
        <strong>Details</strong>
        <span className="grow" />
        {onClose && (
          <button type="button" className="cdClose" aria-label="Close the details" title="Close the details" onClick={onClose}>
            ×
          </button>
        )}
      </div>
      <div className="cdBody">
        <AskLayer where="details: what needs you">{needRows.length > 0 && <Group name="Needs you" rows={needRows} />}</AskLayer>
        {planRow ? <Group name="Plan" rows={[planRow]} /> : planSteps.length > 0 && <AcpPlan steps={planSteps} />}
        <Group name="Resources" rows={resRows} none="What you open from this chat is listed here: a file or a proposal it names, once you open it." />
        {workRows.length > 0 && <Group name="Sub-agents and jobs" rows={workRows} />}
        <ChatFavorites skey={skey} how={how} done={done} />
        <Options skey={skey} phone={phone} onDone={onDone} />
      </div>
    </aside>
  );
}

/** A group: its name and count, its first rows, "N more", and a search once it holds more than SEARCH_AT. */
function Group({ name, rows, none }: { name: string; rows: Row[]; none?: string }) {
  const [all, setAll] = useState(false);
  const [q, setQ] = useState("");
  const found = q ? rows.filter((r) => (r.text + " " + (r.title ?? "")).toLowerCase().includes(q.toLowerCase())) : rows;
  const shown = all || q ? found : found.slice(0, FIRST);
  return (
    <section className="cdGroup" aria-label={name}>
      <h3 className="cdH">
        {name}
        {rows.length > 0 && <span className="cdCount">{rows.length}</span>}
      </h3>
      {rows.length > SEARCH_AT && <input className="cdSearch" type="search" placeholder={"Search " + name.toLowerCase()} aria-label={"Search " + name.toLowerCase()} value={q} onChange={(e) => setQ(e.target.value)} />}
      {rows.length === 0 && none && <p className="cdNone">{none}</p>}
      <ul className="cdList">
        {shown.map((r) => (
          <li key={r.key} className={"cdRow" + (r.needs ? " needs" : "") + (r.undo ? " gone" : "")}>
            {r.undo ? (
              <>
                <span className="cdText muted">Removed · {r.text}</span>
                <button type="button" className="cdAct" onClick={r.undo}>
                  Undo
                </button>
              </>
            ) : (
              <>
                <button type="button" className="cdOpen" title={r.title ?? r.text} onClick={r.act ? undefined : r.open} tabIndex={r.act ? -1 : 0} aria-label={r.act ? undefined : "Open " + r.text}>
                  {r.needs && <span className="detailsDot" aria-hidden="true" />}
                  <span className="cdText">{r.text}</span>
                  {r.meta && <span className="cdMeta">{r.meta}</span>}
                </button>
                {r.remove && (
                  <button type="button" className="cdRemove" aria-label={"Remove " + r.text + " from this list"} title="Remove from this list (the resource stays)" onClick={r.remove}>
                    ×
                  </button>
                )}
                {r.act && (
                  <button type="button" className="cdAct" onClick={r.open} aria-label={r.act + " " + r.text}>
                    {r.act}
                  </button>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      {!q && found.length > shown.length && (
        <button type="button" className="cdMore" onClick={() => setAll(true)}>
          {found.length - shown.length} more
        </button>
      )}
      {all && !q && rows.length > FIRST && (
        <button type="button" className="cdMore" onClick={() => setAll(false)}>
          Fewer
        </button>
      )}
    </section>
  );
}

const planMark = (st: string) => (st === "completed" ? "✓" : st === "in_progress" ? "▸" : "○");

/** The agent's own plan (no dund plan behind it): its steps, folded below the first few. */
function AcpPlan({ steps }: { steps: { content: string; status: string }[] }) {
  const done = steps.filter((p) => p.status === "completed").length;
  const rows: Row[] = steps.map((p, i) => ({ key: "p" + i, text: planMark(p.status) + " " + p.content }));
  return (
    <div className="cdPlan">
      <Group name={`Plan · ${done} of ${steps.length} done`} rows={rows} />
    </div>
  );
}

/** The chats favorited to this one (Options' "Favorite in …" on a chat under it). */
function ChatFavorites({ skey, how, done }: { skey: string; how: "tab" | "new"; done: (f: () => void) => () => void }) {
  const pins = usePinned(favSection(skey));
  if (!pins.length) return null;
  const rows: Row[] = pins.map((p) => {
    const [key, cwd = ""] = p.key.split("\n");
    const [host, agent, ...id] = key.split("/");
    return { key: p.key, text: p.title || id.join("/"), open: done(() => store.resumeSession(host, agent, id.join("/"), cwd, how)) };
  });
  return <Group name="Favorites" rows={rows} />;
}

/** The chat's options: rename, pin to the side bar (a global favorite), favorite in its parent; on a phone, Report a bug. */
function Options({ skey, phone, onDone }: { skey: string; phone?: boolean; onDone?: () => void }) {
  const s = store.useStore((x) => x.sessions[skey]);
  const favs = useFavorites();
  const up = useChain(s?.host ?? "", s?.agent ?? "", s?.id ?? "");
  const [renaming, setRenaming] = useState(false);
  const [name, setName] = useState("");
  const [err, setErr] = useState("");
  const parentPins = usePinned(up.length || (s && subOf(s.id)) ? favSection(parentKeyOf(s!, up)) : "");
  if (!s) return null;
  const pinned = isFavorite(skey, favs);
  const parent = up.length ? up[up.length - 1] : undefined;
  const pk = parentKeyOf(s, up);
  const pinKey = favPinKey(skey, s.cwd);
  const inParent = !!pk && isPinned(favSection(pk), pinKey, parentPins);
  const title = sessionName(s);
  const save = async () => {
    const t = name.trim();
    if (!t || t === s.title) return setRenaming(false);
    try {
      await renameSession(s.host, s.agent, s.id, t);
      setRenaming(false);
    } catch (e) {
      setErr(String((e as Error).message ?? e));
    }
  };
  return (
    <section className="cdGroup cdOptions" aria-label="Options">
      <h3 className="cdH">Options</h3>
      {/* Its folder in full (the side bar's row cuts it; docs/product.md principle 12, "the folder as context"). */}
      <p className="cdFolder" title={`${s.cwd} @ ${s.host}`}>
        {s.cwd} <span className="cdFolderHost">@ {s.host}</span>
      </p>
      {renaming ? (
        <input
          className="cdSearch"
          aria-label={"Rename " + title}
          autoFocus
          maxLength={40}
          value={name}
          title={err || undefined}
          aria-invalid={err ? true : undefined}
          onChange={(e) => {
            setName(e.target.value);
            setErr("");
          }}
          onKeyDown={(e) => {
            e.stopPropagation();
            if (e.key === "Enter") void save();
            else if (e.key === "Escape") setRenaming(false);
          }}
          onBlur={() => setRenaming(false)}
        />
      ) : (
        <button
          type="button"
          className="cdOpt"
          onClick={() => {
            setName(s.title || "");
            setRenaming(true);
          }}
        >
          Rename
        </button>
      )}
      <button type="button" className="cdOpt" aria-pressed={pinned} onClick={() => void (pinned ? removeFavorite(skey) : addFavorite({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, title: s.title }))}>
        {pinned ? "Unpin from the side bar" : "Pin to the side bar"}
      </button>
      {pk && (
        <button type="button" className="cdOpt" aria-pressed={inParent} onClick={() => void togglePin({ section: favSection(pk), key: pinKey, host: s.host, title })}>
          {inParent ? "Unfavorite in " : "Favorite in "}
          {parent?.title || "its parent"}
        </button>
      )}
      {phone && (
        <button
          type="button"
          className="cdOpt"
          onClick={() => {
            onDone?.();
            openBug();
          }}
        >
          Report a bug
        </button>
      )}
    </section>
  );
}

/** The session key of chat s's parent: the chain's last chat above it, else the "<parent>.<n>" shape's; "" none. */
function parentKeyOf(s: { host: string; agent: string; id: string }, up: { agent: string; sessionId: string }[]): string {
  const u = up[up.length - 1];
  if (u) return sessionKey(s.host, u.agent, u.sessionId);
  const p = subOf(s.id)?.parent;
  return p ? sessionKey(s.host, s.agent, p) : "";
}

export function IconDetails() {
  return (
    <svg width={20} height={20} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
      <path d="M14.5 4.5v15M17 9h1M17 12h1" />
    </svg>
  );
}
