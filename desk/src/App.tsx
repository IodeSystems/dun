import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useDeskLayers } from "./back";
import { BrowserTile } from "./browser/BrowserTile";
import { EmptyDesk } from "./EmptyDesk";
import { FolderPicker } from "./FolderPicker";
import { MCPPanel } from "./mcp/MCPPanel";
import { Finder } from "./editor/Finder";
import * as editor from "./editor/state";
import { winSessionKey, winTitle } from "./hosts";
import { identStyle, useWinIdent, WinIdentIcon } from "./Ident";
import * as keys from "./keys";
import { IconSidebar, navKey, SideNav } from "./nav/SideNav";
import { PHONE_QUERY } from "./phone/model";
import { Phone } from "./phone/Phone";
import { status } from "./session";
import * as store from "./store";
import { ForkAsk, Sessions } from "./SessionList";
import { Switcher } from "./Switcher";
import { FilesTile } from "./tiles/FilesTile";
import { HostsTile } from "./tiles/HostsTile";
import { newTab } from "./term/open";
import { SessionTile } from "./tiles/SessionTile";
import * as wm from "./wm";
import * as hostless from "./relay/app";
import { Dialogs, Onboard } from "./relay/ui";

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
    // Phone or tiles, as the viewport turns and resizes (phone/model.ts).
    const mq = matchMedia(PHONE_QUERY);
    const m = () => store.set({ phone: mq.matches, mode: null });
    mq.addEventListener("change", m);
    return () => {
      window.removeEventListener("keydown", h, true);
      mq.removeEventListener("change", m);
    };
  }, []);
  const hl = hostless.useHostless((s) => s.on && s.phase);
  if (hl === "setup") return <Onboard />;
  if (authed === false) return <Login />;
  if (authed === null) return <div className="center muted">{error ?? "Connecting to the gateway…"}</div>;
  return (
    <>
      {phone ? <Phone /> : <Desk />}
      {hl === "ready" && <Dialogs />}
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
  const layout = store.useStore((s) => s.layout);
  const mode = store.useStore((s) => s.mode);
  const switcher = store.useStore((s) => s.switcher);
  const toast = store.useStore((s) => s.toast);
  const host = store.useStore((s) => s.host);
  const hints = store.useStore((s) => s.hints);
  const sidenav = store.useStore((s) => s.sidenav);
  const auth = store.useStore((s) => s.auth);
  const zoomed = layout.zoom ? wm.findLeaf(layout, layout.zoom) : undefined;
  return (
    <div className={"desk" + (mode ? " moding" : "")}>
      <header>
        <button
          className={"navToggle" + (sidenav ? " on" : "")}
          aria-label={sidenav ? "Collapse the side bar" : "Expand the side bar"}
          aria-expanded={sidenav}
          aria-controls="sidenav"
          title={`${sidenav ? "Collapse" : "Expand"} the side bar (${navKey})`}
          onMouseDown={(e) => e.preventDefault()} // the focused tile keeps the keys
          onClick={() => store.set({ sidenav: !sidenav })}
        >
          <IconSidebar />
        </button>
        <strong>dun-acp</strong>
        <nav aria-label="Desks">
          <button className="deskTab on">Main</button>
        </nav>
        <span className="grow" />
        <button className="switch" onClick={() => store.set({ switcher: true })}>
          <span>Switch to…</span>
          <kbd>{navigator.platform.startsWith("Mac") ? "⌘K" : "Ctrl K"}</kbd>
        </button>
        <span className="muted">{host}</span>
        <Sessions />
        {auth.session && (
          <span className="muted">
            {auth.email} <button onClick={() => void store.logOut()}>Log out</button>
          </span>
        )}
      </header>
      <div className="deskBody">
        {/* Clicks here leave the keys with the focused tile; Tab still reaches it. */}
        <nav id="sidenav" className={"sidenav" + (sidenav ? "" : " collapsed")} aria-label="Side bar: sessions, windows, hosts" onMouseDown={(e) => e.preventDefault()}>
          <SideNav variant="rail" collapsed={!sidenav} />
        </nav>
        <main>
          {!layout.root && <EmptyDesk />}
          {zoomed ? <Tile leaf={zoomed} /> : layout.root && <NodeView node={layout.root} />}
        </main>
      </div>
      {hints && (
        <footer>
          <span>
            <kbd>Shift Shift</kbd> window mode: <kbd>h j k l</kbd> focus, <kbd>H J K L</kbd> move, <kbd>f</kbd> zoom, <kbd>r</kbd> resize
          </span>
          <span>
            <kbd>{navigator.platform.startsWith("Mac") ? "⌘K" : "Ctrl K"}</kbd> switch
          </span>
          <span>
            <kbd>{navKey}</kbd> side bar
          </span>
          <span className="grow" />
          <span>
            <kbd>Shift Shift H</kbd> hide this bar
          </span>
        </footer>
      )}
      {mode && (
        <div className="keybar" role="status">
          <strong>{mode === "resize" ? "RESIZE" : "WINDOW"}</strong>
          {(mode === "resize" ? keys.resizeHints : keys.windowHints).map(([k, d]) => (
            <span key={k}>
              <kbd>{k}</kbd> {d}
            </span>
          ))}
        </div>
      )}
      {switcher && <Switcher />}
      <Finder />
      <FolderPicker />
      <ForkAsk />
      <MCPPanel />
      {toast && (
        <div className="toast" role="status">
          {toast}
        </div>
      )}
    </div>
  );
}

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
      store.layout((l) => wm.drag(l, split.id, i, pos - start));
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

function Tile({ leaf }: { leaf: wm.Leaf }) {
  const focused = store.useStore((s) => s.layout.focus === leaf.id);
  const wins = store.useStore((s) => s.wins);
  const sessions = store.useStore((s) => s.sessions);
  const host = store.useStore((s) => s.host);
  const zoom = store.useStore((s) => s.layout.zoom);
  editor.useTick(); // editors' unsaved marks
  const active = leaf.tabs[leaf.active];
  const win = wins[active];
  const ident = identStyle(useWinIdent(win)); // the session's colour (Ident.tsx)
  const titleOf = (id: string) => winTitle(wins[id], host);
  const dotOf = (id: string) => {
    const w = wins[id];
    if (w?.kind === "editor") return editor.hooks.status?.(w.host, w.path) ?? "none";
    if (w?.kind !== "session") return "none";
    const s = sessions[winSessionKey(w)];
    return s ? status(s) : "disconnected";
  };
  return (
    <section className={"tile" + (focused ? " focused" : "") + ident.className} style={ident.style} onPointerDown={() => store.layout((l) => wm.focus(l, leaf.id))} aria-label={titleOf(active)}>
      <div className="tabs" role="tablist">
        {leaf.tabs.map((id) => (
          <button key={id} role="tab" aria-selected={id === active} className={id === active ? "tab on" : "tab"} onClick={() => store.focusWin(id)}>
            <span className={"dot " + dotOf(id)} />
            <WinIdentIcon win={wins[id]} />
            {titleOf(id)}
            {wins[id]?.kind === "session" && id === active && <span className="mono muted small"> {(wins[id] as any).cwd}</span>}
          </button>
        ))}
        {win?.kind === "terminal" && (
          <button className="tabAdd" aria-label="New terminal tab" title="New terminal tab, in the same folder (Ctrl+Shift+T)" onClick={() => newTab(win.id)}>
            +
          </button>
        )}
        <span className="grow" />
        <button className="tbtn" onClick={() => store.layout((l) => (l.focus === leaf.id ? wm.toggleZoom(l) : wm.toggleZoom(wm.focus(l, leaf.id))))}>
          {zoom === leaf.id ? "Unzoom" : "Zoom"}
        </button>
        <button className="tbtn" aria-label="Close" onClick={() => store.closeWin(active)}>
          ×
        </button>
      </div>
      <div className="body">
        {!win ? null : win.kind === "hosts" ? (
          <HostsTile />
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
        ) : (
          <SessionTile skey={winSessionKey(win)} />
        )}
      </div>
    </section>
  );
}
