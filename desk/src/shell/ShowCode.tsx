// Show a code (docs/relay.md "Either side shows the code", reverse steps
// 1, 2 and 5): this browser, in no system yet, shows a QR a device already
// in the system scans in Add a device, Scan its code. It waits on the
// relay's slot before it shows the QR; the device in sends the join link
// sealed with the QR's secret; the person confirms here, and the join runs
// at the system's own address, as today's, with the 2-digit number.

import { useEffect, useState } from "react";
import { renderSVG } from "uqr";
import { waitSlot, type SlotDrop, type SlotWaiter } from "./slot";
import { joinCode, joinLink, labelOf, remember, systemAt } from "./systems";

/** Whether the relay at relay takes a code from a new device (/relay/info pair_for). */
export async function pairFor(relay: string): Promise<boolean> {
  try {
    const r = await fetch(new URL("/relay/info", relay), { cache: "no-store" });
    return r.ok && (await r.json())?.pair_for === true;
  } catch {
    return false;
  }
}

/** The drop's join, checked: a system's own address on this relay and a join code; else why not. */
export function checkDrop(d: SlotDrop, relay: string): { origin: string; code: string } | { error: string } {
  const label = labelOf(d.origin);
  const origin = label ? systemAt(label, relay) : "";
  const m = /^#join=([^&]+)$/.exec(d.link);
  const code = m ? joinCode(m[1]) : null;
  if (!origin || origin !== new URL(d.origin).origin || !code) return { error: "The other device sent a link that is not its system's address on this relay. Nothing was joined." };
  return { origin, code };
}

type State = { s: "checking" } | { s: "unsupported" } | { s: "waiting"; w: SlotWaiter } | { s: "expired" } | { s: "drop"; name: string; origin: string; code: string } | { s: "failed"; why: string };

export function ShowCode({ relay, close, go = (h) => location.assign(h) }: { relay: string; close: () => void; go?: (href: string) => void }) {
  const [st, setSt] = useState<State>({ s: "checking" });
  const [round, setRound] = useState(0);
  useEffect(() => {
    let live = true;
    let mine: SlotWaiter | null = null;
    setSt({ s: "checking" });
    void (async () => {
      try {
        if (!(await pairFor(relay))) return live && setSt({ s: "unsupported" });
        if (!live) return;
        mine = await waitSlot(relay);
        if (!live) return mine.cancel();
        setSt({ s: "waiting", w: mine });
        const d = await mine.recv();
        if (!live) return;
        const j = checkDrop(d, relay);
        setSt("error" in j ? { s: "failed", why: j.error } : { s: "drop", name: d.name || "A system", ...j });
      } catch (e) {
        if (!live) return;
        // The slot died or expired: a new code while someone is looking, else none on an unattended screen.
        if (mine && document.visibilityState === "visible") setRound((r) => r + 1);
        else if (mine) setSt({ s: "expired" });
        else setSt({ s: "failed", why: e instanceof Error ? e.message : String(e) });
      }
    })();
    return () => {
      live = false;
      mine?.cancel();
    };
  }, [relay, round]);

  const host = new URL(relay).host;
  return (
    <div className="shellForm" aria-label="Show a code to scan">
      {st.s === "checking" && <p className="muted small">Asking the relay for a code…</p>}
      {st.s === "unsupported" && <p className="err">This relay can't take a code from this device. Type the code from the device already in.</p>}
      {st.s === "waiting" && (
        <>
          <p className="small">On a device already in the system: Add a device, Scan its code.</p>
          <div className="shellQR" aria-label="The code to scan" dangerouslySetInnerHTML={{ __html: renderSVG(st.w.link, { ecc: "M", border: 2 }) }} />
          <p className="muted small" aria-label="The relay">
            Relay: <span className="mono">{host}</span>. The code works once, for 5 minutes.
          </p>
        </>
      )}
      {st.s === "expired" && <p role="status">This code expired.</p>}
      {st.s === "drop" && (
        <>
          <p>
            Join <strong>{st.name}</strong>?
          </p>
          <p className="muted small mono">{st.origin}</p>
        </>
      )}
      {st.s === "failed" && (
        <p className="err" role="alert">
          {st.why}
        </p>
      )}
      <div className="sysButtons">
        <button type="button" onClick={close}>
          {st.s === "unsupported" ? "Back" : "Cancel"}
        </button>
        {st.s === "drop" && (
          <button
            className="primary"
            autoFocus
            onClick={() => {
              remember(st.name, st.origin);
              go(joinLink(st.origin, st.code, true, true));
            }}
          >
            Join
          </button>
        )}
        {(st.s === "expired" || st.s === "failed") && (
          <button className="primary" onClick={() => setRound((r) => r + 1)}>
            New code
          </button>
        )}
      </div>
    </div>
  );
}
