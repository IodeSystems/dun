// The desk's sessions as a list (sessions.ts): those with a window and
// those closed but still running, each opened again with one click, and
// ended for real only after asking. The top bar's session count opens it
// (Sessions, below); the empty desk and the phone's overview show the
// closed ones.

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ClipPath } from "./ClipPath";
import { sessionName } from "./hosts";
import { ago, cleanUpEmpty, hasMoreDund, listedInfoOf, moreDund, previousOf, sourceText, useDundInfo, useEmptyLogs, useLogged, type Logged } from "./recent";
import { oneLine, sessionRows, sessionSnippet, statusWord, type SessionRow } from "./sessions";
import * as store from "./store";

export function SessionList({ rows, onOpen, how = "new", autoFocus = false }: { rows: SessionRow[]; onOpen?: () => void; how?: "new" | "tab" | "right" | "down"; autoFocus?: boolean }) {
  const [asking, setAsking] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const first = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (autoFocus) first.current?.focus();
  }, [autoFocus]);
  return (
    <ul className="sessList" aria-label="Sessions">
      {rows.map((r, i) => {
        const s = r.s;
        const open = () => {
          onOpen?.();
          store.reopenSession(r.key, how);
        };
        return (
          <li key={r.key} className={"sessRow" + (asking === r.key ? " asking" : "")}>
            <button className="sessMain" onClick={open} ref={i === 0 ? first : undefined} aria-label={`${r.win ? "Show" : "Open"} ${sessionName(s)} (${s.agent} @ ${s.host}), ${statusWord[r.status]}`}>
              <span className={"dot " + r.status} />
              <span className="sessText">
                <span className="sessLabel">{sessionName(s)}</span>
                {sessionSnippet(s) && <span className="sessDetail">{sessionSnippet(s)}</span>}
                <ClipPath className="sessDetail mono" path={s.cwd} home={store.homeOf(s.host)} />
              </span>
              <span className={"sessState " + r.status}>{r.win ? statusWord[r.status] : r.status === "ended" ? "ended" : "closed · " + statusWord[r.status]}</span>
            </button>
            {asking === r.key ? (
              <div className="sessAsk" role="group" aria-label="End this session?">
                <span className="small">
                  End it? {r.status === "ended" ? "The desk forgets it." : "The agent stops, and its host deletes the conversation's log."}
                </span>
                <button onClick={() => setAsking(null)} autoFocus>
                  Cancel
                </button>
                <button
                  className="danger"
                  disabled={busy}
                  onClick={async () => {
                    setBusy(true);
                    await store.endSession(r.key);
                    setBusy(false);
                    setAsking(null);
                  }}
                >
                  End session
                </button>
              </div>
            ) : (
              <div className="sessActs">
                <button className="sessEnd" onClick={() => setAsking(r.key)} title="End this session for good (asks first)">
                  End…
                </button>
                <button className="primary" onClick={open}>
                  {r.win ? "Show" : "Open"}
                </button>
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** Sessions a host has logs of that the desk does not hold (recent.ts): one click brings one back. */
export function PreviousList({ rows, onOpen, how = "new" }: { rows: Logged[]; onOpen?: () => void; how?: "new" | "tab" | "right" | "down" }) {
  return (
    <ul className="sessList" aria-label="Previous sessions">
      {rows.map((l) => {
        const open = () => {
          onOpen?.();
          openPrevious(l, how);
        };
        const snip = oneLine(l.last || l.prompt || "");
        const mark = sourceText(l);
        const running = l.live || l.status === "live" || l.status === "idle";
        return (
          <li key={l.host + "/" + l.agent + "/" + l.sessionId} className="sessRow">
            <button
              className="sessMain"
              onClick={open}
              aria-label={`Open the ${l.dund ? "dun" : l.listed ? l.source : "earlier"} session ${sessionName(l)}${snip ? `: ${snip}` : ""}${mark ? ` (${mark})` : ""} with ${l.agent} @ ${l.host}`}
              title={l.listed ? (l.inUse ? `${l.source} may have this session open elsewhere (${l.clients?.join(", ") || "it changed just now"}): opening offers a fork` : `One of ${l.source}'s sessions on ${l.host}: opening resumes it`) : l.dund ? `A dun session on ${l.host}, started from ${l.source || "dun"}: opening it ${l.status === "saved" ? "resumes it" : "attaches to it, alongside " + (l.clients?.join(", ") || "its engine")}` : undefined}
            >
              <span className={"dot " + (l.state === "busy" ? "working" : l.state === "asking" ? "waiting" : running ? "idle" : "none")} />
              <span className="sessText">
                <span className="sessLabel">
                  {mark && <span className={"srcMark" + (l.dund || l.listed ? " " + (l.inUse ? "inuse" : (l.status ?? "saved")) : "")}>{mark}</span>}
                  {sessionName(l)}
                </span>
                {snip && <span className="sessDetail">{snip}</span>}
                <ClipPath className="sessDetail mono" path={l.cwd} home={store.homeOf(l.host)} />
              </span>
              <span className="sessState">{(l.live ? "running · " : "") + ago(Date.parse(l.updated))}</span>
            </button>
            <div className="sessActs">
              <button className="primary" onClick={open}>
                Open
              </button>
            </div>
          </li>
        );
      })}
    </ul>
  );
}

// Whether the session list is open: the top bar's count opens it, and so
// do the side navigation's "Previous sessions…" (nav/SideNav.tsx) and, on
// the phone, its drawer (as a full-screen sheet, SessionSheet).
let listOpen = false;
const listSubs = new Set<() => void>();
function setListOpen(v: boolean) {
  if (listOpen === v) return;
  listOpen = v;
  for (const f of listSubs) f();
}
function useListOpen(): boolean {
  return useSyncExternalStore(
    (f) => {
      listSubs.add(f);
      return () => listSubs.delete(f);
    },
    () => listOpen,
  );
}

/** Opens the session list (the top bar's popover; a sheet on the phone). */
export function openSessionList() {
  setListOpen(true);
}

export function closeSessionList() {
  setListOpen(false);
}

/**
 * "Clean up N empty sessions": the logs of sessions nothing was asked in
 * (opened and left before closing an empty session deleted it), which the
 * list leaves out. No confirmation: there is nothing in them.
 */
function CleanUpEmpty({ host, n }: { host: string; n: number }) {
  const [busy, setBusy] = useState(false);
  return (
    <button
      className="sessMoreBtn"
      disabled={busy}
      title="Sessions nothing was asked in: no message, no history. They are not listed."
      onClick={() => {
        setBusy(true);
        cleanUpEmpty(host)
          .then((k) => store.toast(`Removed ${k} empty session${k === 1 ? "" : "s"}.`))
          .catch((e) => store.toast(`Could not clean up: ${(e as Error).message}`))
          .finally(() => setBusy(false));
      }}
    >
      Clean up {n} empty session{n === 1 ? "" : "s"}
    </button>
  );
}

/** The list's body: each host's active sessions and its previous ones. */
function SessionsPanel({ onOpen, how = "new" }: { onOpen: () => void; how?: "new" | "tab" | "right" | "down" }) {
  const st = store.useStore((s) => s);
  const rows = sessionRows(st);
  const n = rows.length;
  const logged = useLogged(st, true); // asked again as the list opens
  const dund = useDundInfo();
  const empties = useEmptyLogs();
  const [shown, setShown] = useState<Record<string, number>>({});
  const hostNames = [...new Set([...st.hosts.map((h) => h.name), ...rows.map((r) => r.s.host)])];
  return (
    <>
      {hostNames.map((h) => {
        const act = rows.filter((r) => r.s.host === h);
        const all = previousOf(logged[h] ?? [], st.sessions);
        const limit = shown[h] ?? 8;
        const prev = all.slice(0, limit);
        const more = all.length > limit || hasMoreDund(dund[h], listedInfoOf(h));
        const showMore = () => {
          setShown({ ...shown, [h]: limit + 20 });
          if (all.length <= limit + 20 && hasMoreDund(dund[h], listedInfoOf(h))) void moreDund(h);
        };
        const empty = empties[h] ?? 0;
        if (!act.length && !prev.length && !empty) return null;
        return (
          <div key={h} className="sessHost">
            {hostNames.length > 1 && <h3 className="sessHostName">{h}</h3>}
            {act.length > 0 && (
              <>
                <h4>Active</h4>
                <SessionList rows={act} onOpen={onOpen} how={how} autoFocus={h === hostNames[0]} />
              </>
            )}
            {prev.length > 0 && (
              <>
                <h4>Previous</h4>
                <PreviousList rows={prev} onOpen={onOpen} how={how} />
                {more && (
                  <button className="sessMoreBtn" onClick={showMore}>
                    More…
                  </button>
                )}
                {dund[h]?.error && <p className="muted small">dun's sessions: {dund[h]?.error}</p>}
              </>
            )}
            {empty > 0 && <CleanUpEmpty host={h} n={empty} />}
          </div>
        );
      })}
      {n === 0 && !hostNames.some((h) => previousOf(logged[h] ?? [], st.sessions).length) && <p className="muted sessNone">No sessions yet. Start one from the side bar, the empty desk, or the switcher.</p>}
    </>
  );
}

/** The top bar's session count, and the list it opens. */
export function Sessions() {
  const st = store.useStore((s) => s);
  const open = useListOpen();
  const rows = sessionRows(st);
  const closed = rows.filter((r) => !r.win).length;
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setListOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setListOpen(false);
    addEventListener("pointerdown", away);
    addEventListener("keydown", esc);
    return () => {
      removeEventListener("pointerdown", away);
      removeEventListener("keydown", esc);
    };
  }, [open]);
  const n = rows.length;
  return (
    <div className="sessMenu" ref={box}>
      <button className={"sessCount" + (open ? " on" : "")} aria-expanded={open} aria-haspopup="dialog" onClick={() => setListOpen(!open)} title="The sessions on this desk: open, and closed but still running">
        {n} session{n === 1 ? "" : "s"}
        {closed > 0 && <span className="sessClosed">{closed} closed</span>}
      </button>
      {open && (
        <div className="sessPop" role="dialog" aria-label="Sessions">
          <div className="sessPopHead">
            <strong>Sessions</strong>
            <span className="muted small">Closing a window keeps its session running (one with nothing in it goes); End stops it.</span>
          </div>
          <SessionsPanel onOpen={() => setListOpen(false)} />
        </div>
      )}
    </div>
  );
}

/** The phone's session list: the same list, full screen, Done to leave. */
export function SessionSheet() {
  const open = useListOpen();
  useEffect(() => {
    if (!open) return;
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setListOpen(false);
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [open]);
  if (!open) return null;
  return (
    <div className="pSheet" role="dialog" aria-modal="true" aria-label="Sessions">
      <div className="pOvHead">
        <strong>Sessions</strong>
        <span className="grow" />
        <button onClick={() => setListOpen(false)}>Done</button>
      </div>
      <div className="pSheetBody">
        <SessionsPanel how="tab" onOpen={() => setListOpen(false)} />
      </div>
    </div>
  );
}

/** Whether the session list is open (the phone's Back closes it). */
export { useListOpen as useSessionListOpen };

// ---- opening a previous session

/**
 * Opens a previous session: session/load through its host (recent.ts),
 * except one of an agent's own sessions that looks open in another client
 * (an editor's Claude): every ACP client runs its own agent process, so
 * two would write one conversation and diverge. That asks first, a fork
 * being the safe choice (ForkAsk).
 */
export function openPrevious(l: Logged, how: "new" | "tab" | "right" | "down" = "new") {
  if (l.listed && l.inUse) {
    askFork = { l, how };
    for (const f of askSubs) f();
    return;
  }
  store.resumeSession(l.host, l.agent, l.sessionId, l.cwd, how);
}

let askFork: { l: Logged; how: "new" | "tab" | "right" | "down" } | null = null;
const askSubs = new Set<() => void>();
function closeAsk() {
  askFork = null;
  for (const f of askSubs) f();
}

/** The question before opening a session another client may have open. */
export function ForkAsk() {
  const a = useSyncExternalStore(
    (f) => {
      askSubs.add(f);
      return () => askSubs.delete(f);
    },
    () => askFork,
  );
  const primary = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!a) return;
    primary.current?.focus();
    const esc = (e: KeyboardEvent) => e.key === "Escape" && closeAsk();
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [a]);
  if (!a) return null;
  const { l, how } = a;
  const where = l.clients?.length ? `open in another ${l.source} process (${l.clients.join(", ")})` : "active in the last minutes";
  return (
    <div className="scrim" onMouseDown={closeAsk}>
      <div className="forkAsk" role="dialog" aria-modal="true" aria-labelledby="forkAskTitle" onMouseDown={(e) => e.stopPropagation()}>
        <h2 id="forkAskTitle">{sessionName(l)}</h2>
        <p>
          This {l.source} session is {where}. It may be open in IntelliJ or another client. Resuming it here runs a second {l.source} on the same conversation, and the two diverge.
        </p>
        <p className="muted small">A fork is a new session that starts from the conversation so far; the original stays as it is.</p>
        <div className="forkActs">
          <button onClick={closeAsk}>Cancel</button>
          <span className="grow" />
          <button
            onClick={() => {
              closeAsk();
              store.resumeSession(l.host, l.agent, l.sessionId, l.cwd, how);
            }}
          >
            Resume anyway
          </button>
          <button
            className="primary"
            ref={primary}
            onClick={() => {
              closeAsk();
              void store.forkSession(l.host, l.agent, l.sessionId, l.cwd, how);
            }}
          >
            Fork
          </button>
        </div>
      </div>
    </div>
  );
}
