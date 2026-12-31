// The app at an apex (docs/relay.md "One origin per system", "The landing
// page"): no system runs here and none is kept here. It lists only what
// the person chose to keep on this page (a name and an address each), and
// makes a new system on its own origin, or joins one the person has at
// its own origin. A system's desk runs only at its own address.

import { useState } from "react";
import { systemColour } from "./origin";
import { ShowCode } from "./ShowCode";
import { forgetKnown, joinAt, labelOf, newSystem, parseJoin, remember, switchTo, useKnown } from "./systems";
import "./shell.css";

/**
 * pair: the page was opened with a #pair= link (shell/slot.ts takePair): a
 * phone camera opened a code another device shows. It hands nothing on
 * (docs/relay.md O6) and says where to scan it.
 */
export function Landing({ apex, pair = false }: { apex: string; pair?: boolean }) {
  const list = useKnown();
  const [adding, setAdding] = useState<null | "new" | "join" | "show">(null);
  return (
    <div className="center shell">
      <main className="shellCard" aria-label="Your systems">
        <h1>dun</h1>
        <p className="muted">Each system is its own address: what one holds is never kept, shown or sent at another, or here.</p>
        {pair && (
          <p className="shellNote" role="note">
            Open your system on this phone, then Add a device, Scan its code.
          </p>
        )}
        {list.length > 0 && (
          <ul className="shellList" aria-label="Systems kept on this page">
            {list.map((k) => (
              <li key={k.url}>
                <button className="shellOpen" onClick={() => switchTo(k.url)} title={k.url}>
                  <span className="sysDot" style={{ background: systemColour(labelOf(k.url)) }} aria-hidden />
                  {k.name}
                </button>
                <button className="linkish small" onClick={() => forgetKnown(k.url)} aria-label={`Forget ${k.name} on this page`} title="Forget it on this page (nothing changes in it)">
                  Forget here
                </button>
              </li>
            ))}
          </ul>
        )}
        {adding === "new" ? <NewSystem apex={apex} close={() => setAdding(null)} /> : adding === "join" ? <JoinOne close={() => setAdding(null)} show={() => setAdding("show")} /> : adding === "show" ? <ShowCode relay={location.origin} close={() => setAdding("join")} /> : <AddChoice join={() => setAdding("join")} make={() => setAdding("new")} />}
      </main>
    </div>
  );
}

/** A new system: its name, whether to keep it on this page, then its own address. */
export function NewSystem({ apex, close, keepLabel = "List it on this page" }: { apex: string; close: () => void; keepLabel?: string }) {
  const [name, setName] = useState("");
  const [keep, setKeep] = useState(true);
  const [busy, setBusy] = useState(false);
  return (
    <form
      className="shellForm"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!name.trim()) return;
        setBusy(true);
        const n = await newSystem(name, apex);
        if (keep) remember(name, n.url);
        location.assign(n.go);
      }}
    >
      <label htmlFor="newSysName">The new system's name</label>
      <input id="newSysName" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} placeholder="Work" autoFocus />
      <label className="small shellCheck">
        <input type="checkbox" checked={keep} onChange={(e) => setKeep(e.target.checked)} /> {keepLabel}
      </label>
      <p className="muted small">It gets its own address, where this browser makes its key for it and you set up its authenticator.</p>
      <div className="sysButtons">
        <button type="button" onClick={close} disabled={busy}>
          Cancel
        </button>
        <button className="primary" type="submit" disabled={busy || !name.trim()}>
          Make it
        </button>
      </div>
    </form>
  );
}

/** Add a system's two ways: join one the person has, or make a new one (null: this page cannot make one). */
export function AddChoice({ join, make }: { join: () => void; make: (() => void) | null }) {
  return (
    <div className="sysButtons">
      <button onClick={join} autoFocus={!make}>
        Join one I have
      </button>
      {make && (
        <button className="primary" onClick={make} autoFocus>
          Make a new one
        </button>
      )}
    </div>
  );
}

/**
 * Joins a system the person has: the link its Add a device gives, or its
 * address and code apart, and the name to list it by here. Nothing is sent
 * from this page: it keeps the name and address (keepLabel's list) and goes
 * to the system's own address, where the code is used.
 */
export function JoinOne({ close, keepLabel = "this page", show }: { close: () => void; keepLabel?: string; show?: () => void }) {
  const [link, setLink] = useState("");
  const [code, setCode] = useState("");
  const [name, setName] = useState("");
  const [err, setErr] = useState<string | null>(null);
  return (
    <form
      className="shellForm"
      autoComplete="off"
      onSubmit={(e) => {
        e.preventDefault();
        const j = parseJoin(link, code);
        if ("error" in j) return setErr(j.error);
        try {
          joinAt(name, j.url, j.code);
        } catch (x) {
          setErr(x instanceof Error ? x.message : String(x));
        }
      }}
    >
      <p className="muted small">On a device already in it, choose Add a device: it gives a link, or an address and a code.</p>
      {show && (
        <p className="small">
          <button type="button" className="linkish" onClick={show}>
            Show a code to scan
          </button>{" "}
          <span className="muted">when the device already in has a camera</span>
        </p>
      )}
      <label htmlFor="joinLink">The link, or the system's address</label>
      <input id="joinLink" className="mono" value={link} onChange={(e) => (setLink(e.target.value), setErr(null))} placeholder="https://<id>.app.example/#join=…" autoCapitalize="none" autoComplete="off" spellCheck={false} autoFocus />
      <label htmlFor="joinCodeHere">The code, if the link has none</label>
      <input id="joinCodeHere" className="mono" value={code} onChange={(e) => (setCode(e.target.value), setErr(null))} placeholder="7-guitar-orbit-velvet" autoCapitalize="none" autoComplete="off" spellCheck={false} />
      <label htmlFor="joinName">Its name on {keepLabel}</label>
      <input id="joinName" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} placeholder="Personal" />
      {err && <p className="err">{err}</p>}
      <div className="sysButtons">
        <button type="button" onClick={close}>
          Cancel
        </button>
        <button className="primary" type="submit" disabled={!link.trim() || !name.trim()}>
          Join
        </button>
      </div>
    </form>
  );
}
