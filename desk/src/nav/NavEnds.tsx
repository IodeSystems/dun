// The desktop side bar's two ends (Carl 2026-12-11: "header bar on desktop
// (switch to, domain, session, closed) doesn't need to exist; session
// should be full height"): what the desk's header held. At the top, the
// side bar's own toggle and Switch to… (Ctrl/Cmd+K); at the foot, small,
// this desk's host, its sessions' count (and its list) and the signed-in
// account. Collapsed to icons, the top keeps both as icons and the foot
// goes (the rail's hosts stand for it).

import { Sessions } from "../SessionList";
import * as store from "../store";
import { IconSidebar, navKey } from "./SideNav";

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");
export const switchKey = mac ? "⌘K" : "Ctrl K";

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

export function NavFoot({ open }: { open: boolean }) {
  const host = store.useStore((s) => s.host);
  const auth = store.useStore((s) => s.auth);
  if (!open) return null;
  return (
    <div className="navFoot">
      <div className="navFootRow">
        <span className="navFootHost" title={`dun-acp on ${host}`}>
          dun-acp <span className="mono">{host}</span>
        </span>
        <span className="grow" />
        <Sessions />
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

function IconSearch() {
  return (
    <svg width={16} height={16} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.9} strokeLinecap="round" aria-hidden>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m16 16 4.5 4.5" />
    </svg>
  );
}
