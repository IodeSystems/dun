// The desk's sessions as a list (sessions.ts): those with a window and
// those closed but still running, each opened again with one click, and
// ended for real only after asking. The top bar's session count opens it
// (Sessions, below); the empty desk and the phone's overview show the
// closed ones.

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { tilde } from "./hosts";
import { ago, hasMoreDund, moreDund, previousOf, sourceText, useDundInfo, useLogged, type Logged } from "./recent";
import { sessionDetail, sessionRows, statusWord, type SessionRow } from "./sessions";
import * as store from "./store";

export function SessionList({ rows, onOpen, how = "right", autoFocus = false }: { rows: SessionRow[]; onOpen?: () => void; how?: "tab" | "right" | "down"; autoFocus?: boolean }) {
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
            <button className="sessMain" onClick={open} ref={i === 0 ? first : undefined} aria-label={`${r.win ? "Show" : "Open"} ${s.agent} @ ${s.host}, ${statusWord[r.status]}`}>
              <span className={"dot " + r.status} />
              <span className="sessText">
                <span className="sessLabel">
                  {s.agent} <span className="muted">@ {s.host}</span>
                </span>
                <span className="sessDetail mono">{tilde(sessionDetail(s), store.homeOf(s.host))}</span>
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
export function PreviousList({ rows, onOpen, how = "right" }: { rows: Logged[]; onOpen?: () => void; how?: "tab" | "right" | "down" }) {
  return (
    <ul className="sessList" aria-label="Previous sessions">
      {rows.map((l) => {
        const open = () => {
          onOpen?.();
          store.resumeSession(l.host, l.agent, l.sessionId, l.cwd, how);
        };
        const cwd = tilde(l.cwd, store.homeOf(l.host));
        const mark = sourceText(l);
        const running = l.live || l.status === "live" || l.status === "idle";
        return (
          <li key={l.host + "/" + l.agent + "/" + l.sessionId} className="sessRow">
            <button
              className="sessMain"
              onClick={open}
              aria-label={`Open the ${l.dund ? "dun" : "earlier"} session ${l.title || l.prompt || l.sessionId}${mark ? ` (${mark})` : ""} with ${l.agent} @ ${l.host}`}
              title={l.dund ? `A dun session on ${l.host}, started from ${l.source || "dun"}: opening it ${l.status === "saved" ? "resumes it" : "attaches to it, alongside " + (l.clients?.join(", ") || "its engine")}` : undefined}
            >
              <span className={"dot " + (l.state === "busy" ? "working" : l.state === "asking" ? "waiting" : running ? "idle" : "none")} />
              <span className="sessText">
                <span className="sessLabel">
                  {mark && <span className={"srcMark" + (l.dund ? " " + (l.status ?? "saved") : "")}>{mark}</span>}
                  {l.title || l.prompt || <span className="muted">No prompt yet</span>}
                </span>
                <span className="sessDetail mono">
                  {l.agent} · {cwd}
                </span>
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

/** The list's body: each host's active sessions and its previous ones. */
function SessionsPanel({ onOpen, how = "right" }: { onOpen: () => void; how?: "tab" | "right" | "down" }) {
  const st = store.useStore((s) => s);
  const rows = sessionRows(st);
  const n = rows.length;
  const logged = useLogged(st, true); // asked again as the list opens
  const dund = useDundInfo();
  const [shown, setShown] = useState<Record<string, number>>({});
  const hostNames = [...new Set([...st.hosts.map((h) => h.name), ...rows.map((r) => r.s.host)])];
  return (
    <>
      {hostNames.map((h) => {
        const act = rows.filter((r) => r.s.host === h);
        const all = previousOf(logged[h] ?? [], st.sessions);
        const limit = shown[h] ?? 8;
        const prev = all.slice(0, limit);
        const more = all.length > limit || hasMoreDund(dund[h]);
        const showMore = () => {
          setShown({ ...shown, [h]: limit + 20 });
          if (all.length <= limit + 20 && hasMoreDund(dund[h])) void moreDund(h);
        };
        if (!act.length && !prev.length) return null;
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
            <span className="muted small">Closing a window keeps its session running; End stops it.</span>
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
