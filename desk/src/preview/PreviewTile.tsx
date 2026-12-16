// A preview window (open.ts): the host's /preview/ route in a sandboxed
// frame. The frame is an opaque origin twice over (its sandbox has no
// allow-same-origin, and the host's answer carries CSP sandbox), so the
// page cannot read the desk's storage or cookies, and its requests to the
// gateway carry none. In the hostless app the frame's own requests would
// reach the relay in the clear, so the host inlines the page (bundle.go)
// and the frame gets it as srcdoc, with no network. A port is shown only
// after the person said yes for that host and port (allow.ts).

import * as fwd from "./forward";
import { thisMachine } from "./local";
import { ChoiceList } from "../forms/ChoiceList";
import { useEffect, useState, useSyncExternalStore } from "react";
import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import * as hostless from "../relay/app";
import * as store from "../store";
import { openBrowserAt } from "../browser/open";
import { allowPort, portAllowed } from "./allow";
import { portURL, type PreviewWin } from "./open";
import "./preview.css";

/** What the frame may do: scripts, forms, popups; never the desk's origin, never the top window. */
export const SANDBOX = "allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads";

type Shown = { url: string; doc?: undefined } | { doc: string; url?: undefined };


export function PreviewTile({ win }: { win: PreviewWin }) {
  const [allowed, setAllowed] = useState(() => !win.port || portAllowed(win.host, win.port));
  const [shown, setShown] = useState<Shown | null>(null);
  const [err, setErr] = useState("");
  const [n, setN] = useState(0);
  const bundled = hostless.active();

  useEffect(() => {
    if (!allowed) return;
    let live = true;
    setErr("");
    (async () => {
      const r = await gwFetch(hostPath(win.host, "preview/open"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(win.port ? { port: win.port } : { path: win.path }),
      });
      if (r.status === 401) store.set({ authed: false });
      if (!r.ok) throw new Error((await r.text()).trim() || `the host answered ${r.status}`);
      const j = (await r.json()) as { url: string };
      let url = hostPath(win.host, j.url);
      if (win.port) url += (win.urlPath ?? "/").replace(/^\/+/, "");
      if (!bundled) return { url };
      const b = await gwFetch(url + (url.includes("?") ? "&" : "?") + "dun-bundle=1", { credentials: "same-origin" });
      if (!b.ok) throw new Error((await b.text()).trim() || `the host answered ${b.status}`);
      return { doc: await b.text() };
    })().then(
      (s) => live && setShown(s),
      (e) => live && setErr(String(e?.message ?? e)),
    );
    return () => {
      live = false;
    };
  }, [allowed, n, win.host, win.path, win.port, win.urlPath, bundled]);

  const where = win.port ? portURL(win.port, win.urlPath) : (win.path ?? "");
  if (!allowed && win.port) {
    return (
      <div className="pane preview">
        <div className="pvAsk" role="alertdialog" aria-label="Show a port">
          <ChoiceList
            question={
              <>
                Show <span className="mono">localhost:{win.port}</span> from {win.host}?
              </>
            }
            context={<p className="muted">A service on {win.host}'s loopback, shown here through its gateway in a sandboxed frame. It cannot read this desk or its sign-in. Asked once per host and port, in this browser.</p>}
            choices={[
              { id: "show", label: "Show" },
              { id: "cancel", label: "Cancel", muted: true },
            ]}
            onPick={(id) => {
              if (id === "cancel") return store.closeWin(win.id);
              allowPort(win.host, win.port!);
              setAllowed(true);
            }}
            onCancel={() => store.closeWin(win.id)}
            autoFocus={false}
          />
        </div>
      </div>
    );
  }
  return (
    <div className="pane preview" aria-label={"Preview of " + where}>
      <div className="bBar pvBar">
        <button className="tbtn" title="Reload" aria-label="Reload" onClick={() => setN((x) => x + 1)}>
          ↻
        </button>
        <span className="pvWhere mono" title={where}>
          {where}
        </span>
        {bundled && (
          <span className="pvNote" title="Through the relay: the page with its CSS, scripts and images inlined by the host, loaded once; what it fetches later does not load">
            snapshot
          </span>
        )}
        {win.port && (
          <button className="tbtn pvAct" title={`Open ${where} in ${win.host}'s own browser, live`} onClick={() => void openBrowserAt(win.host, where)}>
            In {win.host}'s browser
          </button>
        )}
        {win.port && fwd.canForward(win.host) && <ForwardAct host={win.host} port={win.port} urlPath={win.urlPath} />}
        {win.port && thisMachine(win.host) && (
          <a className="pvAct" href={where} target="_blank" rel="noopener noreferrer" title="This browser is on the host: the port itself, in a new tab">
            {where.replace(/^http:\/\//, "")} ↗
          </a>
        )}
      </div>
      {err ? (
        <div className="center muted pvErr">
          <p>{err}</p>
          <button onClick={() => setN((x) => x + 1)}>Try again</button>
        </div>
      ) : !shown ? (
        <div className="center muted">Opening…</div>
      ) : shown.url ? (
        <iframe key={n} className="pvFrame" title={where} src={shown.url} sandbox={SANDBOX} referrerPolicy="no-referrer" />
      ) : (
        <iframe key={n} className="pvFrame" title={where} srcDoc={shown.doc} sandbox={SANDBOX} referrerPolicy="no-referrer" />
      )}
    </div>
  );
}

/**
 * A port on another host, at localhost on this machine through a forward
 * (forward.ts): "Open here" starts one; an open one shows its local port,
 * and × closes it.
 */
function ForwardAct({ host, port, urlPath }: { host: string; port: number; urlPath?: string }) {
  const f = useSyncExternalStore(fwd.subscribe, () => fwd.forwardOf(host, port)?.bound ?? 0);
  const [why, setWhy] = useState("");
  const open = () => {
    setWhy("");
    fwd.openForwarded(host, port, urlPath).catch((e) => setWhy(String(e?.message ?? e)));
  };
  if (!f) {
    return (
      <button className="tbtn pvAct" title={why || `Forward ${host}'s localhost:${port} to this machine and open it in a tab, at its own origin`} onClick={open}>
        Open here
      </button>
    );
  }
  return (
    <span className="pvAct">
      <a href={"#"} onClick={(e) => (e.preventDefault(), open())} title={`${host}'s localhost:${port}, forwarded to this machine`}>
        localhost:{f} ↗
      </a>
      <button className="tbtn" aria-label="Close the forward" title="Close the forward: the port here stops listening" onClick={() => fwd.closeForward(`${host}:${port}`)}>
        ×
      </button>
    </span>
  );
}
