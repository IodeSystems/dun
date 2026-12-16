// The app at an apex (docs/relay.md "One origin per system", "The landing
// page"): no system runs here and none is kept here. It lists only what
// the person chose to keep on this page (a name and an address each), and
// makes a new system on its own origin. A system's desk runs only at its
// own address.

import { useState } from "react";
import { systemColour } from "./origin";
import { forgetKnown, labelOf, newSystem, remember, switchTo, useKnown } from "./systems";
import "./shell.css";

export function Landing({ apex }: { apex: string }) {
  const list = useKnown();
  const [adding, setAdding] = useState<null | "new" | "have">(null);
  return (
    <div className="center shell">
      <main className="shellCard" aria-label="Your systems">
        <h1>dun</h1>
        <p className="muted">Each system is its own address: what one holds is never kept, shown or sent at another, or here.</p>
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
        {adding === "new" ? <NewSystem apex={apex} close={() => setAdding(null)} /> : adding === "have" ? <HaveOne close={() => setAdding(null)} /> : (
          <div className="sysButtons">
            <button onClick={() => setAdding("have")}>I have one</button>
            <button className="primary" onClick={() => setAdding("new")} autoFocus>
              Add a system
            </button>
          </div>
        )}
        <p className="muted small">To join a system you have on another device: there, choose Add a device. It shows the address to open on this one, and a code.</p>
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

/** A system the person has: keep its name and address on this page. */
export function HaveOne({ close }: { close: () => void }) {
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [err, setErr] = useState<string | null>(null);
  return (
    <form
      className="shellForm"
      onSubmit={(e) => {
        e.preventDefault();
        try {
          remember(name, url.trim());
          close();
        } catch (x) {
          setErr(x instanceof Error ? x.message : String(x));
        }
      }}
    >
      <label htmlFor="haveName">Its name here</label>
      <input id="haveName" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} autoFocus />
      <label htmlFor="haveURL">Its address</label>
      <input id="haveURL" className="mono" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://<id>.app.example" autoCapitalize="none" spellCheck={false} />
      {err && <p className="err">{err}</p>}
      <div className="sysButtons">
        <button type="button" onClick={close}>
          Cancel
        </button>
        <button className="primary" type="submit" disabled={!name.trim() || !url.trim()}>
          Keep it
        </button>
      </div>
    </form>
  );
}
