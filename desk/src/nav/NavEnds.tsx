// The desktop side bar's two ends (Carl 2026-12-11: "header bar on desktop
// (switch to, domain, session, closed) doesn't need to exist; session
// should be full height"): what the desk's header held. At the top, the
// side bar's own toggle and Switch to… (the palette: Alt+X, ⌘K); at the foot, small,
// this desk's host, its sessions' count (and its list) and the signed-in
// account. Collapsed to icons, the top keeps both as icons and the foot
// goes (the rail's hosts stand for it).

import { useEffect, useState } from "react";
import { Sessions } from "../SessionList";
import { install, installEnv, installOffer, onInstallChange, type Offer } from "../pwa";
import * as store from "../store";
import { getTheme, nextTheme, setTheme } from "../theme";
import { IconSidebar, navKey } from "./SideNav";
import { runAction } from "../debug/actions";

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");
/** The palette's key (keymap/palette.ts): ⌘K on a Mac, Alt X elsewhere (and Ctrl K outside a text box). */
export const switchKey = mac ? "⌘K" : "Alt X";

export function NavHead({ open }: { open: boolean }) {
  const toggle = (
    <button
      className={"navToggle" + (open ? " on" : "")}
      aria-label={open ? "Collapse the side bar" : "Expand the side bar"}
      aria-expanded={open}
      aria-controls="sidenav"
      title={`${open ? "Collapse" : "Expand"} the side bar (${navKey})`}
      onClick={() => store.set({ sidenav: !open })}
    >
      <IconSidebar />
    </button>
  );
  if (!open)
    return (
      <div className="navHead col">
        {toggle}
        <button className="navToggle" aria-label={`Switch to… (${switchKey})`} title={`Switch to… (${switchKey})`} onClick={() => store.set({ switcher: true })}>
          <IconSearch />
        </button>
      </div>
    );
  return (
    <div className="navHead">
      {toggle}
      <button className="navSwitch" onClick={() => store.set({ switcher: true })} title="Switch to a session, a window, a file, or start something">
        <IconSearch />
        <span>Switch to…</span>
        <kbd>{switchKey}</kbd>
      </button>
    </div>
  );
}

/** The install offer (pwa.ts): the browser's prompt, a hint, or nothing once installed. */
export function useInstallOffer(): Offer {
  const [offer, setOffer] = useState(() => installOffer(installEnv()));
  useEffect(() => onInstallChange(() => setOffer(installOffer(installEnv()))), []);
  return offer;
}

const installTip = "Install dun as an app: its own window, in the Dock or on the home screen";

/** The side bar's install row: a button for the browser's prompt, else the hint. */
export function InstallRow({ offer, className = "navFootRow" }: { offer: Offer; className?: string }) {
  if (!offer) return null;
  return (
    <div className={className}>
      {offer.kind === "prompt" ? (
        <button className="navFootBtn navInstall" onClick={() => void install()} title={installTip}>
          <IconInstall />
          {offer.text}
        </button>
      ) : (
        <span className="navFootHost navInstallHint" title={installTip}>
          {offer.text}
        </span>
      )}
    </div>
  );
}

export function NavFoot({ open }: { open: boolean }) {
  const host = store.useStore((s) => s.host);
  const auth = store.useStore((s) => s.auth);
  const offer = useInstallOffer();
  const [theme, setThemeNow] = useState(getTheme);
  if (!open) return null;
  return (
    <div className="navFoot">
      <InstallRow offer={offer} />
      <div className="navFootRow">
        <span className="navFootHost" title={`dun-acp on ${host}`}>
          dun-acp <span className="mono">{host}</span>
        </span>
        <span className="grow" />
        <Sessions />
      </div>
      <div className="navFootRow">
        <button className="navFootBtn" onClick={() => runAction("debug.toggle")} title="The debug panel: network, rendering, timings, errors (also in Ctrl K)">
          Debug
        </button>
        <button
          className="navFootBtn"
          onClick={() => {
            const next = nextTheme(theme);
            setTheme(next);
            setThemeNow(next);
          }}
          title={`Theme: ${theme} — the next is ${nextTheme(theme)}`}
        >
          Theme
        </button>
        <span className="grow" />
        <button className="navFootBtn" onClick={() => runAction("debug.report")} title="Report a bug: what happened, with the debug report">
          Report a bug
        </button>
      </div>
      {auth.session && (
        <div className="navFootRow">
          <span className="navFootHost" title={auth.email}>
            {auth.email}
          </span>
          <span className="grow" />
          <button className="navFootBtn" onClick={() => void store.logOut()}>
            Log out
          </button>
        </div>
      )}
    </div>
  );
}

function IconInstall() {
  return (
    <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.9} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <rect x="3" y="4" width="18" height="13" rx="2" />
      <path d="M12 7.5v6m-2.5-2.5 2.5 2.5 2.5-2.5M8 20.5h8" />
    </svg>
  );
}

function IconSearch() {
  return (
    <svg width={16} height={16} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.9} strokeLinecap="round" aria-hidden>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m16 16 4.5 4.5" />
    </svg>
  );
}
