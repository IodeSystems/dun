// The desk's sessions as a list (sessions.ts): those with a window and
// those closed but still running, each opened again with one click, and
// ended for real only after asking. The top bar's session count opens it
// (Sessions, below); the empty desk and the phone's overview show the
// closed ones.

import { useEffect, useRef, useState } from "react";
import { ago, previousOf, useLogged, type Logged } from "./recent";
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
                <span className="sessDetail mono">{sessionDetail(s)}</span>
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
        const hm = store.homeOf(l.host);
        const cwd = hm && l.cwd.startsWith(hm + "/") ? "~" + l.cwd.slice(hm.length) : l.cwd;
        return (
          <li key={l.host + "/" + l.agent + "/" + l.sessionId} className="sessRow">
            <button className="sessMain" onClick={open} aria-label={`Open the earlier session ${l.title || l.prompt || l.sessionId} with ${l.agent} @ ${l.host}`}>
              <span className={"dot " + (l.live ? "idle" : "none")} />
              <span className="sessText">
                <span className="sessLabel">{l.title || l.prompt || <span className="muted">No prompt yet</span>}</span>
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

/** The top bar's session count, and the list it opens. */
export function Sessions() {
  const st = store.useStore((s) => s);
  const [open, setOpen] = useState(false);
  const rows = sessionRows(st);
  const closed = rows.filter((r) => !r.win).length;
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    addEventListener("pointerdown", away);
    addEventListener("keydown", esc);
    return () => {
      removeEventListener("pointerdown", away);
      removeEventListener("keydown", esc);
    };
  }, [open]);
  const n = rows.length;
  const logged = useLogged(st);
  const hostNames = [...new Set([...st.hosts.map((h) => h.name), ...rows.map((r) => r.s.host)])];
  return (
    <div className="sessMenu" ref={box}>
      <button className={"sessCount" + (open ? " on" : "")} aria-expanded={open} aria-haspopup="dialog" onClick={() => setOpen(!open)} title="The sessions on this desk: open, and closed but still running">
        {n} session{n === 1 ? "" : "s"}
        {closed > 0 && <span className="sessClosed">{closed} closed</span>}
      </button>
      {open && (
        <div className="sessPop" role="dialog" aria-label="Sessions">
          <div className="sessPopHead">
            <strong>Sessions</strong>
            <span className="muted small">Closing a window keeps its session running; End stops it.</span>
          </div>
          {hostNames.map((h) => {
            const act = rows.filter((r) => r.s.host === h);
            const prev = previousOf(logged[h] ?? [], st.sessions).slice(0, 8);
            if (!act.length && !prev.length) return null;
            return (
              <div key={h} className="sessHost">
                {hostNames.length > 1 && <h3 className="sessHostName">{h}</h3>}
                {act.length > 0 && (
                  <>
                    <h4>Active</h4>
                    <SessionList rows={act} onOpen={() => setOpen(false)} autoFocus={h === hostNames[0]} />
                  </>
                )}
                {prev.length > 0 && (
                  <>
                    <h4>Previous</h4>
                    <PreviousList rows={prev} onOpen={() => setOpen(false)} />
                  </>
                )}
              </div>
            );
          })}
          {n === 0 && !hostNames.some((h) => previousOf(logged[h] ?? [], st.sessions).length) && <p className="muted sessNone">No sessions yet. Start one from the empty desk, Hosts &amp; agents, or the switcher.</p>}
        </div>
      )}
    </div>
  );
}
