// Who has a browser window, in the window: the strip under its URL bar.
// Nobody (a person's own window, or one released), or the session that
// owns it, by its identicon, colour, agent and title: "connected" while it
// is bound, "driving" while it acts (the strip pulses on each tool call).
// The person can Take over and Give back, give the window to another
// session, or release it (browserowner.go).

import { ChoiceList } from "../forms/ChoiceList";
import { useEffect, useRef, useState } from "react";
import { sessionKey } from "../hosts";
import { IdentIcon } from "../Ident";
import { identOf } from "../ident";
import * as store from "../store";
import type { BrowserInfo } from "./open";

/** How a session is named in the browser: its title, else its directory, else its id. */
export function sessionName(host: string, agent: string, sid: string, st: Pick<store.State, "sessions"> = store.get()): string {
  const s = st.sessions[sessionKey(host, agent, sid)];
  if (s?.title) return s.title;
  if (s?.cwd) return s.cwd.replace(/\/+$/, "").split("/").pop() || s.cwd;
  return "session " + sid.slice(0, 8);
}

/** The sessions a window on host can be given to: the desk's, on that host. */
function candidates(host: string, info: BrowserInfo, st: Pick<store.State, "sessions">) {
  return Object.values(st.sessions)
    .filter((s) => s.workspace === host && !s.ended && !(s.agent === info.agent && s.id === info.sessionId))
    .map((s) => ({
      key: s.key,
      agent: s.agent,
      id: s.id,
      name: sessionName(host, s.agent, s.id, st),
    }));
}

export function DriverStrip({ host, info, send }: { host: string; info: BrowserInfo; send: (m: object) => void }) {
  const st = { sessions: store.useStore((s) => s.sessions) };
  const [menu, setMenu] = useState(false);
  const [pulse, setPulse] = useState(false);
  const acts = useRef(info.acts);
  const menuRef = useRef<HTMLDivElement>(null);

  // Each tool call pulses the strip.
  useEffect(() => {
    if (info.acts === acts.current) return;
    acts.current = info.acts;
    setPulse(true);
    const t = setTimeout(() => setPulse(false), 1600);
    return () => clearTimeout(t);
  }, [info.acts]);

  useEffect(() => {
    if (!menu) return;
    const close = (e: PointerEvent) => !menuRef.current?.contains(e.target as Node) && setMenu(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setMenu(false);
    addEventListener("pointerdown", close, true);
    addEventListener("keydown", esc, true);
    return () => {
      removeEventListener("pointerdown", close, true);
      removeEventListener("keydown", esc, true);
    };
  }, [menu]);

  const owner =
    info.agent && info.sessionId
      ? {
          agent: info.agent,
          sid: info.sessionId,
          key: sessionKey(host, info.agent, info.sessionId),
        }
      : null;
  const agentDrives = !!owner && info.driver === "agent";
  const acting = agentDrives && (info.acting || pulse);
  const others = candidates(host, info, st);
  const give = (agent: string, sessionId: string) => {
    setMenu(false);
    send({ t: "assign", agent, sessionId });
  };

  return (
    <div
      className={"bWho" + (owner ? " owned" : "") + (acting ? " acting" : "")}
      style={owner ? ({ "--ident": identOf(owner.key).color } as React.CSSProperties) : undefined}
      role="status"
      aria-label="Who has this browser"
    >
      {owner ? (
        <>
          <IdentIcon skey={owner.key} size={20} />
          <span className="bWhoName">
            <strong>{owner.agent}</strong>
            <span className="muted"> · {sessionName(host, owner.agent, owner.sid, st)}</span>
          </span>
          <span className={"bState" + (agentDrives ? " on" : " you")}>{agentDrives ? (acting ? "driving" : "connected") : "You are driving"}</span>
          {!agentDrives && <span className="bState on quiet">{owner.agent} connected</span>}
        </>
      ) : (
        <>
          <span className="bNobody" aria-hidden="true" />
          <span className="bWhoName muted">No agent has this window</span>
          <span className="bState you">You are driving</span>
        </>
      )}
      <span className="grow" />
      <div className="bGive" ref={menuRef}>
        <button className="bGiveBtn" aria-haspopup="menu" aria-expanded={menu} onClick={() => setMenu((m) => !m)}>
          Give to…
        </button>
        {menu && (
          <div className="bMenu" role="menu" aria-label="Give this window to">
            {others.length === 0 && <div className="bMenuEmpty muted">No other session on {host} is open in this desk.</div>}
            {others.map((o) => (
              <button key={o.key} role="menuitem" onClick={() => give(o.agent, o.id)}>
                <IdentIcon skey={o.key} size={16} />
                <span>
                  <strong>{o.agent}</strong> <span className="muted">· {o.name}</span>
                </span>
              </button>
            ))}
            {owner && (
              <>
                <hr />
                <button role="menuitem" onClick={() => give("", "")}>
                  <span className="bNobody small" aria-hidden="true" />
                  <span>Release: no agent has it</span>
                </button>
              </>
            )}
          </div>
        )}
      </div>
      {owner &&
        (agentDrives ? (
          <button className="primary bTake" onClick={() => send({ t: "take" })}>
            Take over
          </button>
        ) : (
          <button className="bTake" onClick={() => send({ t: "give" })}>
            Give back
          </button>
        ))}
      {info.scriptNote && <div className="bScriptNote small">{info.scriptNote}</div>}
    </div>
  );
}

/** A session asking to use a window no agent has: the person's answer. */
export function ClaimAsk({ host, ask, send }: { host: string; ask: { id: string; agent?: string; sessionId?: string }; send: (m: object) => void }) {
  const st = { sessions: store.useStore((s) => s.sessions) };
  const agent = ask.agent ?? "an agent";
  const key = ask.agent && ask.sessionId ? sessionKey(host, ask.agent, ask.sessionId) : "";
  return (
    <div className="bAsk claim" role="alertdialog" aria-label={`${agent} asks to use this window`} style={key ? ({ "--ident": identOf(key).color } as React.CSSProperties) : undefined}>
      <ChoiceList
        question={
          <span className="bClaimHead">
            {key && <IdentIcon skey={key} size={20} />}
            <span>
              {agent}
              {ask.sessionId && <span className="muted"> · {sessionName(host, agent, ask.sessionId, st)}</span>} wants to use this browser window
            </span>
          </span>
        }
        context={<span className="muted small">It would drive this page; you can take over or take it back at any time. Otherwise it gets a window of its own.</span>}
        choices={[
          { id: "once", label: "Let it use this one" },
          { id: "refuse", label: "Give it its own window", muted: true },
        ]}
        onPick={(choice) => send({ t: "answer", id: ask.id, choice })}
        autoFocus={false}
      />
    </div>
  );
}
