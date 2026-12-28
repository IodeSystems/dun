// The phone's frame (docs/dun-acp.md "The phone shell"; Carl 2026-12-27):
// every framed screen is four regions, top to bottom, and nothing else.
//
//   bar      --ph-bar 44px + the safe area: the menu; the parent's light
//            and name (up), the title; search, Info, the panel
//   tabs     --ph-tabs 40px, when the thing on screen has two or three views
//   content  the rest: one scroll owner (a view's body)
//   foot     the composer bound to a chat, or the verdict's action bar
//
// The window fills the view contract (frame/frame.tsx); the bar's fixed
// parts (the menu, search, the panel's button, the swipe along the bar,
// the content's slide) are Phone's, given through ShellParts. The root is
// marked data-shell: the global 44px floor (phone.css) does not reach
// under it. The keyboard up hides the tabs; a phone on its side shows the
// bar and the foot only around the content (shell.css).

import { createContext, useContext, type CSSProperties, type HTMLAttributes, type ReactNode } from "react";
import type { WinView } from "../frame/frame";
import { useViewTab, ViewPanels, ViewTabs } from "../frame/ViewTabs";
import { MoreMenu } from "../tiles/CBar";
import "./shell.css";

/** Phone's parts of every framed screen. */
export interface ShellParts {
  /** The menu button, at the bar's left. */
  menu: ReactNode;
  /** Search, the first icon at the right. */
  search: ReactNode;
  /** The panel's button for chat skey, at the far right. */
  panel: (skey: string) => ReactNode;
  /** The bar's own: its colour (the chat's ident) and the swipe along it. */
  bar?: HTMLAttributes<HTMLElement> & { className?: string; style?: CSSProperties };
  /** The content's: the slide as windows switch. */
  slide?: { className?: string; style?: CSSProperties; onAnimationEnd?: () => void };
}

const Parts = createContext<ShellParts | null>(null);

/** Gives the framed screens under it Phone's parts. */
export function ShellPartsProvider({ parts, children }: { parts: ShellParts; children: ReactNode }) {
  return <Parts.Provider value={parts}>{children}</Parts.Provider>;
}

export function Shell({ title, parent, panel, mark, info, views, first, onView, foot, children }: WinView) {
  const p = useContext(Parts);
  const [cur, setCur] = useViewTab(views, first);
  const pick = (id: string) => {
    setCur(id);
    onView?.(id);
  };
  const tabs = views && views.length > 1 ? views : undefined;
  const { className: barClass = "", ...bar } = p?.bar ?? {};
  return (
    <div className="phShell" data-shell="">
      <header className={"pHead shBar " + barClass} data-region="bar" {...bar}>
        {p?.menu}
        <div className="shMid">
          {parent && (
            <button type="button" className="shUp" aria-label={`Up to ${parent.name}`} title={`Up to ${parent.name}`} onClick={parent.up}>
              <span className={"dot " + parent.dot} aria-hidden="true" />
              <span className="shUpName">{parent.name}</span>
            </button>
          )}
          <strong className="shTitle" title={title}>
            {title}
          </strong>
        </div>
        {p?.search}
        {info && info.length > 0 && (
          <MoreMenu rows={info} icon={<IconAbout />} label={`Info: ${title}`} title={`About ${title}`} name="Info" badge={mark ? <span className={"pMark dot " + mark} aria-hidden="true" /> : undefined} right />
        )}
        {panel && p?.panel(panel)}
      </header>
      {tabs && (
        <div className="shTabs" data-region="tabs">
          <ViewTabs id={"sh-" + title} label={`${title}: its views`} views={tabs} cur={cur} onPick={pick} />
        </div>
      )}
      <main className={"shContent " + (p?.slide?.className ?? "")} style={p?.slide?.style} onAnimationEnd={p?.slide?.onAnimationEnd} data-region="content">
        {views ? <ViewPanels id={"sh-" + title} views={views} cur={cur} /> : children}
      </main>
      {foot && (
        <footer className="shFoot" data-region="foot">
          {foot}
        </footer>
      )}
    </div>
  );
}

const svg = { width: 22, height: 22, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 2, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

/** Info's icon (and the old bar's About). */
export function IconAbout() {
  return (
    <svg {...svg}>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v5M12 7.5v.01" />
    </svg>
  );
}
