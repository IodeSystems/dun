import { NAV_MIN, NavResize } from "./nav/NavResize";
import { ClipPath } from "./ClipPath";
import { createContext, lazy, Suspense, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Toast } from "./Toast";
import { useDeskLayers } from "./back";
import { BrowserTile } from "./browser/BrowserTile";
import { PreviewTile } from "./preview/PreviewTile";
import { EmptyDesk } from "./EmptyDesk";
import { FolderPicker } from "./FolderPicker";
import { MCPPanel } from "./mcp/MCPPanel";
import { ShareDialogs } from "./tiles/Shares";
import { Finder } from "./editor/Finder";
import * as editor from "./editor/state";
import { winSessionKey, winTitle } from "./hosts";
import { WaitingLink, YourAsksLink } from "./plans/ChatAsks";
import { identStyle, useWinIdent, WinIdentIcon } from "./Ident";
import * as keys from "./keys";
import { KeysHelp, KeysIntro } from "./keymap/KeysUI";
import * as prefs from "./keymap/prefs";
import { modeKeys, resizeKeys } from "./keymap/table";
import { NavHead } from "./nav/NavEnds";
import { ReportFab } from "./nav/ReportFab";
import { SideNav } from "./nav/SideNav";
import { NewSubprojectDialog } from "./projects/NewSubproject";
import * as popout from "./popout";
import { focusedOf, PHONE_QUERY } from "./phone/model";
import { Phone } from "./phone/Phone";
import { AskLayer, askSafe } from "./asklayer";
import { status } from "./session";
import * as store from "./store";
import { watchSeen } from "./nav/seen";
import { ForkAsk } from "./SessionList";
import { CloseDialog } from "./close/CloseAsk";
import { Switcher } from "./Switcher";
import { FilesTile } from "./tiles/FilesTile";
import { HostWindow } from "./tiles/HostWindow";
import { NewHost } from "./tiles/NewHost";
import { HostSecurity } from "./tiles/HostSecurity";
import { Devices } from "./tiles/Devices";
import { newTab } from "./term/open";
import { SessionTile } from "./tiles/SessionTile";
import { tabPress, TabDragLayer } from "./tiles/TabDrag";
import { TabStrip } from "./tiles/TabStrip";
import { openTabMenu, renameWin, setTabUi, TabMenu, tabMenuProps, useTabUi } from "./tiles/TabMenu";
import { RenameField } from "./forms/Menu";
import * as wm from "./wm";
import * as hostless from "./relay/app";
import { Dialogs, Locked, Onboard } from "./relay/ui";
import { DebugTile } from "./debug/DebugTile";
import { Prof } from "./debug/prof";
import { Boundary } from "./debug/Boundary";
import { BugDialog } from "./debug/BugDialog";
import { HostDetailDialog } from "./relay/hoststatus";
import { ArtifactWin } from "./artifact/ArtifactWin";
import { resDot, resNew } from "./artifact/ResourceWin";
import { ChatDetails, DetailsButton } from "./artifact/ChatDetails";
import { setDetailsOpen, useDetailsOpen } from "./artifact/detailsopen";
import { usePlansNow } from "./plans/plans";
import { PlansWin } from "./plans/PlansWin";
import { OverviewWin } from "./overview/OverviewWin";
import { RecentWin } from "./nav/RecentWin";
import { UsageWin } from "./usage/UsageWin";
import { ChildTile } from "./agents/ChildTile";
import { ToolWin } from "./tools/ToolWin";

const EditorTile = lazy(() => import("./editor/EditorTile")); // CodeMirror loads with the first editor
const TerminalTile = lazy(() => import("./term/TerminalTile")); // xterm, with the first terminal

export function App() {
  const authed = store.useStore((s) => s.authed);
  const error = store.useStore((s) => s.error);
  const phone = store.useStore((s) => s.phone);
  useEffect(() => {
    void store.boot();
    const h = (e: KeyboardEvent) => keys.onKeyDown(e);
    window.addEventListener("keydown", h, true);
    window.addEventListener("keydown", keys.afterKeyDown);
    window.addEventListener("pointerdown", keys.onPointerDown, true);
    // Phone or tiles, as the viewport turns and resizes (phone/model.ts).
    const mq = matchMedia(PHONE_QUERY);
    const m = () => store.set({ phone: mq.matches && !store.popoutId, mode: null });
    mq.addEventListener("change", m);
    return () => {
      window.removeEventListener("keydown", h, true);
      window.removeEventListener("keydown", keys.afterKeyDown);
      window.removeEventListener("pointerdown", keys.onPointerDown, true);
      mq.removeEventListener("change", m);
    };
  }, []);
  // When the person last looked at each session (nav/seen.ts): the side bar's Active, by last seen.
  useEffect(() => watchSeen(focusedSession, store.subscribe), []);
  const hl = hostless.useHostless((s) => s.on && s.phase);
  const popout = store.useStore((s) => s.popout);
  if (hl === "setup") return <Onboard />;
  if (hl === "locked") return <Locked />;
  if (authed === false) return <Login />;
  if (authed === null) return <div className="center muted">{error ?? "Connecting to the gateway…"}</div>;
  return (
    <>
      {popout ? <PopOut id={popout} /> : phone ? <Phone /> : <Desk />}
      {hl === "ready" && <Dialogs />}
      <HostDetailDialog />
      <BugDialog />
      {/* The phone has it in the menu's last line and the chat's details' options, never over the reading (docs/decisions.md "The chat's details drawer"). */}
      {!phone && <ReportFab />}
    </>
  );
}

function Login() {
  const auth = store.useStore((s) => s.auth);
  const [token, setToken] = useState("");
  const [err, setErr] = useState<string | null>(null);
  return (
    <div className="center">
      <form
        className="login"
        onSubmit={async (e) => {
          e.preventDefault();
          setErr(await store.login(token.trim()));
        }}
      >
        <h1>dun-acp</h1>
        {auth.oidc && (
          <>
            <p className="muted small">
              Sign in with <span className="mono">{auth.issuer}</span>.
            </p>
            <button className="primary" type="button" autoFocus onClick={() => store.signIn()}>
              Sign in
            </button>
            <p className="or muted small">or with this gateway's token</p>
          </>
        )}
        <label htmlFor="token">This gateway's token</label>
        <input id="token" type="password" autoFocus={!auth.oidc} value={token} onChange={(e) => setToken(e.target.value)} />
        <p className="muted small">
          On the gateway's host, <span className="mono">dun-acp token</span> prints it. It is kept in an HttpOnly cookie.
        </p>
        {err && <p className="err">{err}</p>}
        <button className={auth.oidc ? "" : "primary"} type="submit" disabled={!token.trim()}>
          Log in
        </button>
      </form>
    </div>
  );
}

function Desk() {
  useDeskLayers(true);
  const saved = store.useStore((s) => s.layout);
  const mode = store.useStore((s) => s.mode);
  const switcher = store.useStore((s) => s.switcher);
  const sidenav = store.useStore((s) => s.sidenav);
  const sidenavW = store.useStore((s) => s.sidenavW);
  prefs.usePrefs();
  const mainRef = useRef<HTMLElement>(null);
  const fit = useDeskFit(mainRef);
  // What is drawn: the person's layout folded to the desk's width (wm.view);
  // the saved layout keeps its tiles, so a wider desk draws them again.
  const layout = useMemo(() => (fit ? wm.view(saved, fit) : saved), [saved, fit]);
  const zoomed = layout.zoom ? wm.findLeaf(layout, layout.zoom) : undefined;
  return (
    <div className={"desk" + (mode ? " moding" : "")}>
      <div className="deskBody">
        {/* Clicks here leave the keys with the focused tile (a field, the rename field, takes the focus); Tab still reaches it. */}
        {/* Shown at its width, or hidden: no rail (NavResize.tsx). */}
        <nav
          id="sidenav"
          className={"sidenav" + (sidenav ? "" : " hidden")}
          style={{ "--navW": Math.max(NAV_MIN, sidenavW) + "px" } as React.CSSProperties}
          aria-label="Side bar: sessions, windows, hosts"
          aria-hidden={!sidenav || undefined}
          onMouseDown={(e) => !(e.target instanceof HTMLInputElement) && e.preventDefault()}
        >
          {sidenav && (
            <>
              <NavHead />
              {/* Its own boundary: a throw in it leaves the tiles (asklayer.tsx guards its ask parts inside). */}
              <Boundary where="side bar">
                <Prof id="side bar">
                  <SideNav variant="rail" />
                </Prof>
              </Boundary>
            </>
          )}
        </nav>
        <NavResize open={sidenav} />
        <main ref={mainRef}>
          {!layout.root && <EmptyDesk />}
          <Drawn.Provider value={layout}>{zoomed ? <Tile leaf={zoomed} /> : layout.root && <NodeView node={layout.root} />}</Drawn.Provider>
        </main>
      </div>
      {/* No standing bar of key hints (Carl 2026-12-12: "Remove the overbearing
          help"): the palette's Keyboard shortcuts (or ?) has them. Keyboard
          mode says its keys in one line while it is on. */}
      {mode && (
        <div className="keybar" role="status" data-keymode>
          <strong>{mode === "resize" ? "RESIZE" : "KEYBOARD MODE"}</strong>
          {(mode === "resize" ? resizeKeys : modeKeys()).map(([k, d]) => (
            <span key={k}>
              <kbd>{k}</kbd> {d}
            </span>
          ))}
        </div>
      )}
      {switcher && <Switcher />}
      <Finder />
      <FolderPicker />
      <NewSubprojectDialog />
      <ForkAsk />
      <CloseDialog />
      <MCPPanel />
      <ShareDialogs />
      <TabDragLayer />
      <KeysHelp />
      <KeysIntro />
      <Toast />
    </div>
  );
}

/** The focused window's session's key, "" when it is no session (nav/seen.ts). */
function focusedSession(): string {
  const st = store.get();
  const w = st.wins[focusedOf(st.layout) ?? ""];
  return w?.kind === "session" ? winSessionKey(w) : "";
}

/** The desk's main area in pixels, as it resizes (store.deskFit). */
function useDeskFit(mainRef: React.RefObject<HTMLElement | null>): wm.Fit | null {
  const [fit, setFit] = useState<wm.Fit | null>(null);
  useEffect(() => {
    const el = mainRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => {
      const cs = getComputedStyle(el);
      const w = el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
      const h = el.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom);
      setFit((f) => (f && Math.abs(f.w - w) < 1 && Math.abs(f.h - h) < 1 ? f : { w, h }));
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
      store.setDeskFit(null);
    };
  }, [mainRef]);
  useEffect(() => store.setDeskFit(fit), [fit]);
  return fit;
}

/** The layout the desk draws (wm.view), for its tiles. */
const Drawn = createContext<wm.Layout | null>(null);

function NodeView({ node }: { node: wm.Node }) {
  if (node.t === "leaf") return <Tile leaf={node} />;
  return (
    <div className={"split " + node.dir}>
      {node.kids.map((k, i) => (
        <SplitChild key={k.id} split={node} i={i} kid={k} />
      ))}
    </div>
  );
}

function SplitChild({ split, i, kid }: { split: wm.Split; i: number; kid: wm.Node }) {
  const ref = useRef<HTMLDivElement>(null);
  const onDown = (e: React.PointerEvent) => {
    const parent = ref.current?.parentElement;
    if (!parent) return;
    e.preventDefault();
    const box = parent.getBoundingClientRect();
    const start = split.sizes.slice(0, i).reduce((a, b) => a + b, 0);
    const move = (ev: PointerEvent) => {
      const pos = split.dir === "row" ? (ev.clientX - box.left) / box.width : (ev.clientY - box.top) / box.height;
      // A drag on a folded desk arranges what is drawn (wm.commit).
      store.layout((l) => wm.drag(wm.commit(l, store.fitNow()), split.id, i, pos - start, store.fitNow()));
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.classList.remove("dragging");
    };
    document.body.classList.add("dragging");
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  };
  return (
    <>
      <div ref={ref} className="kid" style={{ flex: `${split.sizes[i]} 1 0` }}>
        <NodeView node={kid} />
      </div>
      {i < split.kids.length - 1 && <div className={"gap " + split.dir} role="separator" aria-label="Resize" onPointerDown={onDown} />}
    </>
  );
}

export function Tile({ leaf, alone = false }: { leaf: wm.Leaf; alone?: boolean }) {
  const drawn = useContext(Drawn); // the desk's drawn layout; a pop-out's is the store's
  const focusId = store.useStore((s) => (drawn ?? s.layout).focus);
  const focused = focusId === leaf.id;
  const popped = store.useStore((s) => s.popped);
  const wins = store.useStore((s) => s.wins);
  const sessions = store.useStore((s) => s.sessions);
  const host = store.useStore((s) => s.host);
  const zoom = store.useStore((s) => (drawn ?? s.layout).zoom);
  const openAsks = usePlansNow().asks;
  editor.useTick(); // editors' unsaved marks
  const active = leaf.tabs[leaf.active];
  const tabUi = useTabUi();
  const win = wins[active];
  const ident = identStyle(useWinIdent(win)); // the session's colour (Ident.tsx)
  const titleOf = (id: string) => winTitle(wins[id], host, sessions);
  const detailsOn = useDetailsOpen(active) && win?.kind === "session";
  const dotOf = (id: string) => {
    const w = wins[id];
    if (w?.kind === "editor") return editor.hooks.status?.(w.host, w.path) ?? "none";
    if ((w?.kind === "artifact" && w.of) || (w?.kind === "tool" && w.job)) return askSafe("tab dot", () => resDot(w, { sessions }, openAsks), "none"); // a chat's resource: working, waits on you, done
    if (w?.kind !== "session") return "none";
    const s = sessions[winSessionKey(w)];
    return s ? status(s) : "disconnected";
  };
  return (
    <section className={"tile" + (focused ? " focused" : "") + (alone ? " alone" : "") + ident.className} style={ident.style} data-win={active} data-leaf={alone ? undefined : leaf.id} onPointerDown={() => focusId !== leaf.id && store.layout((l) => wm.focus(l, leaf.id))} aria-label={titleOf(active)}>
      <div className="tabs">
        <TabStrip rows={leaf.tabs.map((id) => ({ id, title: titleOf(id), dot: dotOf(id) }))} active={active}>
          <div className="tabRow" role="tablist">
            {leaf.tabs.map((id) =>
              tabUi.renaming === id ? (
                <span key={id} className={id === active ? "tab on tabRename" : "tab tabRename"} data-tab={id}>
                  <RenameField value={titleOf(id)} label={`Rename ${titleOf(id)}`} save={(t) => renameWin(id, t)} leave={() => setTabUi({ renaming: null })} />
                </span>
              ) : (
              <button
                key={id}
                role="tab"
                aria-selected={id === active}
                className={id === active ? "tab on" : "tab"}
                data-tab={id}
                title={titleOf(id)}
                onClick={() => store.focusWin(id)}
                onPointerDown={alone ? undefined : (e) => tabPress(e, id, leaf.id, titleOf(id), (at) => openTabMenu(id, leaf.id, at))}
                {...(alone ? {} : tabMenuProps(id, leaf.id))}
              >
                <span className={"dot " + dotOf(id)} />
                {id === active && <WinIdentIcon win={wins[id]} />}
                <span className="tabName">{titleOf(id)}</span>
                {id !== active && wins[id] && <TabNew text={resNew(wins[id], { sessions })} />}
                {popped[id] && <IconPopOut className="tabOut" title="In its own window" />}
                {wins[id]?.kind === "session" && id === active && <ClipPath className="tabCwd mono muted small" path={(wins[id] as any).cwd} home={store.homeOf((wins[id] as any).host)} />}
              </button>
              ),
            )}
          </div>
        </TabStrip>
        {!alone && <TabMenu leaf={leaf.id} title={titleOf} />}
        {win?.kind === "terminal" && (
          <button className="tabAdd" aria-label="New terminal tab" title="New terminal tab, in the same folder (Ctrl+Shift+T)" onClick={() => newTab(win.id)}>
            +
          </button>
        )}
        {/* A session's asks and proposals, and its sub-agents', are in Waiting on you: one link to them (plans/ChatAsks.tsx). */}
        {win?.kind === "session" && !popped[active] && (
          <AskLayer where="tab head">
            <WaitingLink skey={winSessionKey(win)} />
            <YourAsksLink skey={winSessionKey(win)} />
          </AskLayer>
        )}
        {/* The chat's details (artifact/ChatDetails.tsx): one button, the panel beside the chat. */}
        {win?.kind === "session" && !popped[active] && <DetailsButton skey={winSessionKey(win)} open={detailsOn} onClick={() => setDetailsOpen(active, !detailsOn)} className="tabDetails" />}
        <span className={alone ? "tileBtns shown" : "tileBtns"}>
          {alone ? (
            <button className="tbtn" title="Back into its tile on the desk, and close this window" onClick={popout.popoutBack}>
              Bring back
            </button>
          ) : (
            <>
              {win && !popped[active] && (
                <button className="tbtn tbtnIcon" aria-label="Pop out" title="Pop out: into its own browser window (keyboard mode: o)" onClick={() => popout.popOut(active)}>
                  <IconPopOut />
                </button>
              )}
              <button
                className="tbtn tbtnIcon"
                aria-label={zoom === leaf.id ? "Restore" : "Maximize"}
                aria-pressed={zoom === leaf.id}
                title={zoom === leaf.id ? "Restore: back into the layout (keyboard mode: f)" : "Maximize: fill the desk (keyboard mode: f)"}
                onClick={() => store.layout((l) => (l.focus === leaf.id ? wm.toggleZoom(l) : wm.toggleZoom(wm.focus(l, leaf.id))))}
              >
                {zoom === leaf.id ? <IconRestore /> : <IconMaximize />}
              </button>
            </>
          )}
          <button className="tbtn" aria-label="Close" title="Close this tab" onClick={() => store.closeWin(active)}>
            ×
          </button>
        </span>
      </div>
      <div className="body">
        <Boundary key={active} where={win?.kind ?? "tile"}>
        {!win ? null : popped[active] && !alone ? (
          <Popped id={active} title={titleOf(active)} />
        ) : win.kind === "host" ? (
          <Prof id="host">
            <HostWindow host={win.host} />
          </Prof>
        ) : win.kind === "newhost" ? (
          <NewHost />
        ) : win.kind === "hostsec" ? (
          <HostSecurity host={win.host} />
        ) : win.kind === "devices" ? (
          <Devices />
        ) : win.kind === "debug" ? (
          <DebugTile />
        ) : win.kind === "editor" ? (
          <Suspense fallback={<div className="pane muted">Loading the editor…</div>}>
            <EditorTile key={win.id} win={win} focused={focused} />
          </Suspense>
        ) : win.kind === "files" ? (
          <FilesTile win={win} />
        ) : win.kind === "terminal" ? (
          <Suspense fallback={<div className="pane muted">Loading the terminal…</div>}>
            <TerminalTile key={win.id} win={win} focused={focused} />
          </Suspense>
        ) : win.kind === "browser" ? (
          <BrowserTile key={win.id} win={win} focused={focused} />
        ) : win.kind === "preview" ? (
          <PreviewTile key={win.id} win={win} />
        ) : win.kind === "artifact" ? (
          <ArtifactWin key={win.id} win={win} />
        ) : win.kind === "plans" ? (
          <PlansWin view={win.view} />
        ) : win.kind === "overview" ? (
          <OverviewWin />
        ) : win.kind === "recent" ? (
          <RecentWin key={win.id} section={win.section} />
        ) : win.kind === "usage" ? (
          <UsageWin key={win.id} host={win.host} />
        ) : win.kind === "agent" ? (
          <ChildTile key={win.id} win={win} />
        ) : win.kind === "tool" ? (
          <ToolWin key={win.id} win={win} />
        ) : (
          <Prof id="session">
            <div className="withDetails">
              <SessionTile key={win.id} skey={winSessionKey(win)} />
              {detailsOn && (
                <Boundary where="details">
                  <ChatDetails skey={winSessionKey(win)} onClose={() => setDetailsOpen(active, false)} />
                </Boundary>
              )}
            </div>
          </Prof>
        )}
        </Boundary>
      </div>
    </section>
  );
}

/** A resource tab's "1 new": its own chat said something since the tab last showed. */
function TabNew({ text }: { text: string }) {
  return text ? <span className="tabNew">{text}</span> : null;
}

/** A tile's window while it is in its own browser window (popout.ts). */
function Popped({ id, title }: { id: string; title: string }) {
  return (
    <div className="popped">
      <IconPopOut className="poppedIcon" />
      <p>
        <strong>{title}</strong> is in its own window.
      </p>
      <div className="poppedButtons">
        <button onClick={() => popout.showPopout(id)}>Show it</button>
        <button className="primary" onClick={() => popout.bringBack(id)}>
          Bring back
        </button>
      </div>
    </div>
  );
}

/**
 * A pop-out: the one window, the whole browser window (popout.ts). No side
 * bar, no keyboard mode; its tab bar has Bring back and close.
 */
function PopOut({ id }: { id: string }) {
  const layout = store.useStore((s) => s.layout);
  const win = store.useStore((s) => s.wins[id]);
  const done = store.useStore((s) => s.popoutDone);
  const leaf = wm.findLeaf(layout, layout.focus);
  if (!done && (!leaf || !win)) return <div className="center muted">Loading…</div>;
  if (done || !leaf || !win)
    return (
      <div className="center">
        <div className="popGone">
          <p>{done === "back" ? "This window is back on the desk." : done === "closed" ? "This window was closed." : "This window is not on the desk any more."}</p>
          <div className="poppedButtons">
            <button onClick={() => window.close()}>Close</button>
            <button className="primary" onClick={() => location.assign(popout.popoutURL(id).replace(/[?].*$/, ""))}>
              Open the desk
            </button>
          </div>
        </div>
      </div>
    );
  return (
    <div className="desk popout">
      <main className="popMain">
        <Tile leaf={leaf} alone />
      </main>
      <Toast />
    </div>
  );
}

/** Corners pointing out: fill the desk. */
function IconMaximize() {
  return (
    <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M4.5 9.5v-5h5M19.5 9.5v-5h-5M4.5 14.5v5h5M19.5 14.5v5h-5" />
    </svg>
  );
}

/** Corners pointing in: back into the layout. */
function IconRestore() {
  return (
    <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M9.5 4.5v5h-5M14.5 4.5v5h5M9.5 19.5v-5h-5M14.5 19.5v-5h5" />
    </svg>
  );
}

function IconPopOut({ className, title }: { className?: string; title?: string }) {
  return (
    <svg className={className} width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden={title ? undefined : true} role={title ? "img" : undefined} aria-label={title}>
      {title && <title>{title}</title>}
      <path d="M14 4.5h5.5V10M19.5 4.5 11 13M10 5.5H6a1.5 1.5 0 0 0-1.5 1.5v11A1.5 1.5 0 0 0 6 19.5h11a1.5 1.5 0 0 0 1.5-1.5v-4" />
    </svg>
  );
}
