// The side bar's two ends (Carl 2026-12-11: "header bar on desktop (switch
// to, domain, session, closed) doesn't need to exist; session should be
// full height"; 2026-12-15's mockup, docs/mockups/sidebar.html): at the
// top, the side bar's own toggle, Switch to… (the palette: Alt+X, ⌘K) and
// +; at the foot, one line: today's spend, Theme and Debug. Report a bug
// is no longer on that line: it is the floating ReportFab, reachable
// while a dialog blocks the side bar.

import { useEffect, useState } from "react";
import { install, installEnv, installOffer, onInstallChange, type Offer } from "../pwa";
import * as store from "../store";
import { getTheme, nextTheme, setTheme } from "../theme";
import { IconSidebar, navKey, newSession } from "./SideNav";
import { runAction } from "../debug/actions";
import { openBug } from "../debug/BugDialog";
import { SystemSwitch } from "./SystemSwitch";
import { openNow, useYours } from "../yourasks/yourasks";

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");
/** The palette's key (keymap/palette.ts): ⌘K on a Mac, Alt X elsewhere (and Ctrl K outside a text box). */
export const switchKey = mac ? "⌘K" : "Alt X";

/**
 * The side bar's top: the system switcher (the hostless app: its system,
 * the others by name), then its top row (Carl's mockup): its hide toggle (not in the
 * phone's drawer, which closes otherwise), Switch to… with the palette's key,
 * and + (a new session like the focused one, model.ts newSessionTarget).
 */
export function NavHead({ variant = "rail", onDone }: { variant?: "rail" | "drawer"; onDone?: () => void }) {
  const how = variant === "drawer" ? "tab" : "new";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  return (
    <>
    <SystemSwitch onDone={onDone} />
    <div className="navHead">
      {variant === "rail" && (
        <button className="navToggle on" aria-label="Hide the side bar" aria-expanded aria-controls="sidenav" title={`Hide the side bar (${navKey})`} onClick={() => store.set({ sidenav: false })}>
          <IconSidebar />
        </button>
      )}
      <button className="navSwitch" onClick={done(() => store.set({ switcher: true }))} title="Switch to a session, a window, a file, or start something">
        <IconSearch />
        <span>Switch to…</span>
        {variant === "rail" && <kbd>{switchKey}</kbd>}
      </button>
      <button className="navToggle" aria-label="New session" title="New session" onClick={done(() => newSession(how))}>
        <IconPlus />
      </button>
    </div>
    </>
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

/**
 * The side bar's "Your asks" line, first at its foot (docs/product.md "One
 * surface for each thing"; Carl 2026-12-28: "where is the 'My Asks'
 * list?", "it's not clear that I don't have any open asks"): always
 * shown, "Your asks N" (open across every host), "Your asks: none open"
 * at 0, "Your asks" before any host has said. No rows: the window lists
 * them. A click shows the window (store.showYourAsks: the person's place
 * kept when it already shows Your asks).
 */
export function YourAsksLine({ phone, onDone }: { phone: boolean; onDone?: () => void }) {
  const hosts = store.useStore((s) => s.hosts);
  const n = openNow(useYours({ hosts }));
  return (
    <div className="navFootRow">
      <button
        type="button"
        className="navFootBtn navYours"
        onClick={() => {
          store.showYourAsks(phone ? "tab" : "new");
          onDone?.();
        }}
        title="What you asked the agents, open and done"
      >
        {n === undefined ? "Your asks" : n === 0 ? "Your asks: none open" : `Your asks ${n}`}
      </button>
    </div>
  );
}

/**
 * The side bar's foot (Carl's mockup): the Your asks line; the last line,
 * today's spend (model.ts todaySpend), then Theme and Debug; between them,
 * only when there is one, the install offer and, signed in with OIDC, the email and Log out.
 * Report a bug is the floating ReportFab on a desktop, not this line; on a
 * phone it is here (Report) and in the chat's details' options: floating,
 * it sat over the messages.
 */
export function NavFoot({ spent, onDone }: { spent: string; onDone?: () => void }) {
  const auth = store.useStore((s) => s.auth);
  const phone = store.useStore((s) => s.phone); // the phone has no floating report button: it sat over the messages
  const offer = useInstallOffer();
  const [theme, setThemeNow] = useState(getTheme);
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  return (
    <div className="navFoot">
      <YourAsksLine phone={phone} onDone={onDone} />
      <InstallRow offer={offer} />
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
      <div className="navFootRow">
        {spent && (
          <span className="navSpent" title="Spent today: the cost so far of every session active today">
            {spent} today
          </span>
        )}
        <span className="grow" />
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
        <button className="navFootBtn" onClick={done(() => runAction("debug.toggle"))} title="The debug panel: network, rendering, timings, errors (also in Ctrl K)">
          Debug
        </button>
        {phone && (
          <button className="navFootBtn" onClick={done(() => openBug())} title="Report a bug: what happened, with the debug report">
            Report
          </button>
        )}
      </div>
    </div>
  );
}

function IconPlus() {
  return (
    <svg width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" aria-hidden>
      <path d="M12 5v14M5 12h14" />
    </svg>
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
