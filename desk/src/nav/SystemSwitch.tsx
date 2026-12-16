// The system switcher, at the very top of the side bar and the phone's
// drawer (docs/relay.md "The switcher and Ctrl+K only switch"): this
// system's name and colour; opened, the other systems this origin was
// given (a name each, nothing else of them) whose only action is a plain
// navigation to their own address, then Add a system, Devices and Lock.
// Nothing opens by itself.

import { useEffect, useState } from "react";
import * as store from "../store";
import * as app from "../relay/app";
import { ownOrigins, placeOf, systemColour } from "../shell/origin";
import { labelOf, switchTo, useKnown } from "../shell/systems";
import { NewSystem } from "../shell/Landing";
import "../shell/shell.css";

/** The apex new systems are made under, when this page can make them on their own origins (null: not here). */
export function useApex(): string | null {
  const [apex, setApex] = useState<string | null>(null);
  useEffect(() => {
    const p = placeOf();
    if (p.kind === "plain") return;
    let live = true;
    void ownOrigins(p.apex).then((ok) => live && setApex(ok ? p.apex : null));
    return () => {
      live = false;
    };
  }, []);
  return apex;
}

export function SystemSwitch({ onDone }: { onDone?: () => void }) {
  const sys = app.useHostless((s) => (s.on ? s.sys : null));
  const label = app.useHostless((s) => s.relaySys);
  const lockable = app.useHostless((s) => s.lock.state !== "none" && !!s.sys?.members.some((m) => m.kind === "host"));
  const others = useKnown();
  const apex = useApex();
  const [open, setOpen] = useState(false);
  const [adding, setAdding] = useState(false);
  if (!sys) return null;
  const done = (f: () => void) => () => {
    setOpen(false);
    f();
    onDone?.();
  };
  return (
    <div className={"sysSwitch" + (open ? " open" : "")}>
      <button className="sysSwitchCur" aria-expanded={open} aria-label={`System ${sys.name}: switch to another`} onClick={() => (setOpen(!open), setAdding(false))} title="Your systems: each its own address; switching carries nothing">
        <span className="sysDot" style={{ background: systemColour(label) }} aria-hidden />
        <span className="sysSwitchName">{sys.name}</span>
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden className="sysSwitchChev">
          <path d="M2 3.5 5 6.5 8 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
        </svg>
      </button>
      {open && (
        <div className="sysSwitchMenu" role="menu" aria-label="Systems">
          {others.map((k) => (
            <button key={k.url} role="menuitem" className="sysSwitchRow" onClick={() => switchTo(k.url)} title={k.url}>
              <span className="sysDot" style={{ background: systemColour(labelOf(k.url)) }} aria-hidden />
              {k.name}
            </button>
          ))}
          {adding && apex ? (
            <div className="sysSwitchAdd">
              <NewSystem apex={apex} close={() => setAdding(false)} keepLabel="Keep it in this switcher" />
            </div>
          ) : (
            apex && (
              <button role="menuitem" className="sysSwitchRow quiet" onClick={() => setAdding(true)}>
                Add a system…
              </button>
            )
          )}
          <button role="menuitem" className="sysSwitchRow quiet" onClick={done(() => store.openDevices())}>
            Devices…
          </button>
          <button role="menuitem" className="sysSwitchRow quiet" onClick={done(() => app.openDialog({ kind: "system" }))}>
            System settings…
          </button>
          {lockable && (
            <button role="menuitem" className="sysSwitchRow quiet" onClick={done(() => void app.lockNow())}>
              Lock
            </button>
          )}
        </div>
      )}
    </div>
  );
}
