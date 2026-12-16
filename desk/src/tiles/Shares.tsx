// Sharing between hosts, drawn (docs/dun-acp.md "Sharing between hosts";
// Carl's mockup, docs/mockups/routing.html): the Share… dialog on the
// owner (with which hosts, the models, a daily cap per host, the ZDR
// vouch, and, on an owner in a system, the system's approval: the owner
// drafts the offer, relay/Approve.tsx approves it; Stop sharing is the
// withdrawal, approved the same way), the Use
// on <host>… dialog on the host offered it (scope: every session, one
// folder, one session; mode: scripted, the default, or inline), the Map
// (the Hosts section's ⋯: who uses what, by which path; an SVG, no
// library), and the New host model step's "a model another host shares".
// Cancel on the left, the primary on the right; nothing opens by itself.

import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { createPortal } from "react-dom";
import * as store from "../store";
import { Approve } from "../relay/Approve";
import {
  applyLocal,
  edgeLabel,
  fetchShares,
  mapData,
  mapLayout,
  msWords,
  nodeLine,
  offerDrafter,
  offerFromForm,
  shareFormOf,
  sharedModels,
  useFromForm,
  adoptSharedModel,
  putUse,
  usd,
  withdrawAsk,
  zdrWords,
  type MadeOffer,
  type ReceivedOffer,
  type ShareForm,
  type ShareKind,
  type ShareMap,
  type Shares,
  type UseForm,
  type UseScope,
} from "./shares";
import "./shares.css";

const SHARES_MS = 15_000;

/** host's /shares, asked again every 15 s while shown and the page is visible; null not known (an older dun-acp, or down). */
export function useShares(host: string, up: boolean): [Shares | null, () => void] {
  const [sh, setSh] = useState<Shares | null>(null);
  const [n, setN] = useState(0);
  useEffect(() => {
    if (!host || !up) return;
    let live = true;
    const ask = () => void fetchShares(host).then((s) => live && setSh(s));
    ask();
    const t = setInterval(() => document.visibilityState === "visible" && ask(), SHARES_MS);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [host, up, n]);
  return [sh, () => setN((x) => x + 1)];
}

// ---- which dialog is open (one at a time; mounted once, in App and Phone)

export interface ShareReq {
  dlg: "share";
  owner: string;
  kind: ShareKind;
  name: string;
  offer?: MadeOffer;
  /** The provider is on the owner's loopback. */
  local?: boolean;
  /** The hosts it can be offered to: the owner's paired hosts. */
  peers: string[];
  /** The owner is in a system (its /shares says so): the offer is the system's change, approved here; else it is recorded on the owner. */
  system?: boolean;
  onDone?: () => void;
}

export interface UseReq {
  dlg: "use";
  host: string;
  offer: ReceivedOffer & { owner: string };
  home?: string;
  folders: string[];
  sessions: { key: string; name: string }[];
  onDone?: () => void;
}

export type DialogReq = ShareReq | UseReq | { dlg: "map" };

let req: DialogReq | null = null;
const subs = new Set<() => void>();
const setReq = (r: DialogReq | null) => {
  req = r;
  for (const f of subs) f();
};

export const openShare = (r: Omit<ShareReq, "dlg">) => setReq({ dlg: "share", ...r });
export const openUse = (r: Omit<UseReq, "dlg">) => setReq({ dlg: "use", ...r });
export const openShareMap = () => setReq({ dlg: "map" });
export const closeShareDialog = () => setReq(null);

export function ShareDialogs() {
  const r = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => req,
  );
  useEffect(() => {
    if (!r) return;
    const esc = (e: KeyboardEvent) => e.key === "Escape" && closeShareDialog();
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [r]);
  if (!r) return null;
  const body = r.dlg === "share" ? <ShareDialog key={r.owner + r.name} r={r} /> : r.dlg === "use" ? <UseDialog key={r.offer.id} r={r} /> : <MapDialog />;
  return createPortal(
    <div className="scrim shScrim" onMouseDown={closeShareDialog}>
      {body}
    </div>,
    document.body,
  );
}

function Dlg({ label, title, children, wide }: { label: string; title: string; children: ReactNode; wide?: boolean }) {
  return (
    <div className={"shDlg" + (wide ? " wide" : "")} role="dialog" aria-modal="true" aria-label={label} onMouseDown={(e) => e.stopPropagation()}>
      <h3>{title}</h3>
      {children}
    </div>
  );
}

function Fr({ k, children }: { k: string; children: ReactNode }) {
  return (
    <div className="shFr">
      <span className="shK">{k}</span>
      <div className="shV">{children}</div>
    </div>
  );
}

// ---- Share…

function ShareDialog({ r }: { r: ShareReq }) {
  const [f, setF] = useState<ShareForm>(() => shareFormOf(r.kind, r.name, r.offer, r.local));
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [stopping, setStopping] = useState(false);
  const [draft] = useState(() => offerDrafter(r.owner));
  const checked = offerFromForm(f);
  const problem = "error" in checked ? checked.error : "";
  const peers = [...new Set([...r.peers, ...(r.offer?.hosts ?? [])])].filter((h) => h !== r.owner).sort();
  const put = (p: Partial<ShareForm>) => setF({ ...f, ...p });
  const shared = !!r.offer && r.offer.hosts.length > 0;
  const done = () => {
    closeShareDialog();
    r.onDone?.();
  };
  const go = (fn: () => Promise<unknown>) => {
    setBusy(true);
    setErr("");
    fn()
      .then(done)
      .catch((e) => setErr((e as Error).message))
      .finally(() => setBusy(false));
  };
  const share = () => {
    if ("error" in checked) return;
    go(() => applyLocal({ op: "offer", host: r.owner, offer: checked.offer }));
  };
  const stop = () => (r.system ? setStopping(true) : go(() => applyLocal({ op: "withdraw", host: r.owner, kind: r.kind, name: r.name })));
  const title = `Share ${r.name} from ${r.owner}`;
  if (stopping && r.offer)
    return (
      <Dlg label={title} title={title}>
        <p>
          Stop sharing {r.name} with {r.offer.hosts.join(", ")}: their calls and sessions on it end once {r.owner} has the change.
        </p>
        <Approve ask={withdrawAsk(r.offer, r.owner)} action="Stop sharing" danger onCancel={() => setStopping(false)} cancelLabel="Back" onDone={done} />
      </Dlg>
    );
  return (
    <Dlg label={title} title={title}>
      <Fr k="With">
        {peers.length === 0 && <span className="shFaint">No other host is paired with {r.owner}.</span>}
        {peers.map((h) => (
          <label key={h} className="shChk">
            <input type="checkbox" checked={f.hosts.includes(h)} onChange={(e) => put({ hosts: e.target.checked ? [...f.hosts, h] : f.hosts.filter((x) => x !== h) })} />
            {h}
          </label>
        ))}
      </Fr>
      {r.kind === "provider" && (
        <>
          <Fr k="Models">
            <label className="shChk">
              <input type="radio" name="shModels" checked={f.allModels} onChange={() => put({ allModels: true })} />
              all
            </label>
            <label className="shChk">
              <input type="radio" name="shModels" checked={!f.allModels} onChange={() => put({ allModels: false })} />
              pick
            </label>
            {!f.allModels && <input className="mono shField" aria-label="Models to share" value={f.models} onChange={(e) => put({ models: e.target.value })} placeholder="model ids, comma-separated" />}
          </Fr>
          <Fr k="Cap">
            <span className="shCap">
              $<input className="mono shField short" aria-label="Daily cap per host, in USD" inputMode="decimal" required value={f.cap} onChange={(e) => put({ cap: e.target.value })} /> a day for each host · then they're refused
            </span>
          </Fr>
          <Fr k="Data">
            <span>Every call asks for zero data retention; {r.owner} refuses what it can't honour.</span>
            <label className="shChk">
              <input type="checkbox" checked={f.zdr} onChange={(e) => put({ zdr: e.target.checked })} />
              {r.owner} vouches {r.name} keeps no data{r.local ? " (it runs on this machine)" : ""}
            </label>
          </Fr>
        </>
      )}
      <Fr k="Approve">
        <span className="shFaint">{r.system ? `a change to the system: a passkey or your authenticator; it takes effect on ${r.owner} once approved` : `${r.owner} is in no system: the offer is recorded on ${r.owner} and takes effect at once`}</span>
      </Fr>
      {problem && !err && (
        <p className="shFaint shProblem" role="status">
          {problem}
        </p>
      )}
      {err && (
        <p className="hostErr small" role="alert">
          {err}
        </p>
      )}
      {r.system ? (
        <Approve
          ask={() => ("error" in checked ? null : draft(checked.offer))}
          action="Share"
          disabled={!!problem}
          onCancel={closeShareDialog}
          onDone={done}
          autoFocus={false}
          left={
            shared && (
              <button type="button" className="shQuiet" onClick={stop}>
                Stop sharing
              </button>
            )
          }
        />
      ) : (
        <div className="shActs">
          {shared && (
            <button className="shQuiet" disabled={busy} onClick={stop}>
              Stop sharing
            </button>
          )}
          <span className="grow" />
          <button onClick={closeShareDialog}>Cancel</button>
          <button className="primary" disabled={busy || !!problem} onClick={share} title={problem || undefined}>
            {busy ? "Sharing…" : "Share"}
          </button>
        </div>
      )}
    </Dlg>
  );
}

// ---- Use on <host>…

function UseDialog({ r }: { r: UseReq }) {
  const o = r.offer;
  const [f, setF] = useState<UseForm>({ kind: o.kind, id: o.id, scope: "host", path: r.folders[0] ? r.folders[0] : "", session: r.sessions[0]?.key ?? "", mode: "scripted" });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const checked = useFromForm(f, r.home);
  const problem = "error" in checked ? checked.error : "";
  const put = (p: Partial<UseForm>) => setF({ ...f, ...p });
  const use = () => {
    if ("error" in checked) return;
    setBusy(true);
    setErr("");
    putUse(r.host, checked.use)
      .then(() => {
        closeShareDialog();
        r.onDone?.();
        if (o.kind === "provider") void store.refreshHosts().catch(() => {});
      })
      .catch((e) => setErr((e as Error).message))
      .finally(() => setBusy(false));
  };
  const scope = (s: UseScope, label: ReactNode) => (
    <label className="shChk">
      <input type="radio" name="shScope" checked={f.scope === s} onChange={() => put({ scope: s })} />
      {label}
    </label>
  );
  return (
    <Dlg label={`Use ${o.name} on ${r.host}`} title={`Use ${o.name} (from ${o.owner}) on ${r.host}`}>
      <Fr k="For">
        {o.kind === "provider" ? (
          <span>every session on {r.host} · a provider is host-wide</span>
        ) : (
          <span className="shCol">
            {scope("host", `every session on ${r.host}`)}
            {scope(
              "folder",
              <>
                one folder ·{" "}
                <input className="mono shField" aria-label="The folder" list="shFolders" value={f.path} onFocus={() => put({ scope: "folder" })} onChange={(e) => put({ path: e.target.value, scope: "folder" })} placeholder="~/src/project" />
                <datalist id="shFolders">
                  {r.folders.map((p) => (
                    <option key={p} value={p} />
                  ))}
                </datalist>
              </>,
            )}
            {scope(
              "session",
              <>
                one session ·{" "}
                <select aria-label="The session" value={f.session} disabled={r.sessions.length === 0} onFocus={() => put({ scope: "session" })} onChange={(e) => put({ session: e.target.value, scope: "session" })}>
                  {r.sessions.length === 0 && <option value="">none on {r.host}</option>}
                  {r.sessions.map((s) => (
                    <option key={s.key} value={s.key}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </>,
            )}
          </span>
        )}
      </Fr>
      {o.kind === "mcp" && (
        <Fr k="Mode">
          <span className="shCol">
            <label className="shChk">
              <input type="radio" name="shMode" checked={f.mode === "scripted"} onChange={() => put({ mode: "scripted" })} />
              scripted · reached from bash (dunctl mcp)
            </label>
            <label className="shChk">
              <input type="radio" name="shMode" checked={f.mode === "inline"} onChange={() => put({ mode: "inline" })} />
              inline · its tools in the tool list
            </label>
          </span>
        </Fr>
      )}
      {o.kind === "provider" && (
        <Fr k="Terms">
          <span>{[o.models?.length ? o.models.join(", ") : "all its models", o.capUSD ? `cap ${usd(o.capUSD)}/day` : "", zdrWords(o.zdr)].filter(Boolean).join(" · ")}</span>
        </Fr>
      )}
      <Fr k="Runs">
        <span>
          on {o.owner}, with {o.owner}'s {o.kind === "provider" ? "key" : "token"}; {r.host} only calls it
        </span>
      </Fr>
      {(err || (problem && f.scope !== "host")) && (
        <p className="hostErr small" role="alert">
          {err || problem}
        </p>
      )}
      <div className="shActs">
        <span className="grow" />
        <button onClick={closeShareDialog}>Cancel</button>
        <button className="primary" disabled={busy || !!problem} onClick={use}>
          {busy ? "Using…" : "Use it"}
        </button>
      </div>
    </Dlg>
  );
}

// ---- the Map

const MAP_W = 760;
const MAP_H = 330;

function MapDialog() {
  const hosts = store.useStore((s) => s.hosts);
  const [m, setM] = useState<ShareMap | null>(null);
  const names = hosts.map((h) => h.name).join("\u0000");
  useEffect(() => {
    let live = true;
    const up = hosts.filter((h) => h.reachable);
    void Promise.all(up.map((h) => fetchShares(h.name))).then((ss) => {
      if (live)
        setM(
          mapData(
            ss.filter((s): s is Shares => !!s),
            hosts.map((h) => h.name),
          ),
        );
    });
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [names]);
  return (
    <Dlg label="Map: who uses what" title="Who uses what, and by which path" wide>
      {!m ? <p className="shFaint">Asking each host…</p> : <MapView m={m} />}
      <div className="shActs">
        <span className="grow" />
        <button onClick={closeShareDialog}>Close</button>
      </div>
    </Dlg>
  );
}

/** The map as an SVG: a node per host, an edge per owner and user (solid: used; dashed: offered only). */
export function MapView({ m }: { m: ShareMap }) {
  const at = mapLayout(m, MAP_W, MAP_H);
  if (m.edges.length === 0)
    return (
      <p className="shFaint">
        Nothing is shared between {m.nodes.map((n) => n.host).join(", ") || "the hosts"} yet: Share… on a host's provider or MCP server offers it.
      </p>
    );
  return (
    <svg className="shMap" viewBox={`0 0 ${MAP_W} ${MAP_H}`} role="img" aria-label="Who uses what">
      {m.edges.map((e) => {
        const a = at.get(e.from);
        const b = at.get(e.to);
        if (!a || !b) return null;
        // Bend each edge off the straight line, one way per direction, so a pair's two edges do not overlap.
        const dx = b.x - a.x;
        const dy = b.y - a.y;
        const len = Math.hypot(dx, dy) || 1;
        const bend = e.from < e.to ? 26 : -26;
        const cx = (a.x + b.x) / 2 + (-dy / len) * bend;
        const cy = (a.y + b.y) / 2 + (dx / len) * bend;
        const used = e.used.length > 0;
        return (
          <g key={e.from + ">" + e.to} className={"shEdge" + (used ? " used" : "") + (e.offline ? " off" : "")} data-edge={`${e.from}>${e.to}`}>
            <path d={`M${a.x} ${a.y} Q ${cx} ${cy} ${b.x} ${b.y}`} strokeDasharray={used ? undefined : "4 4"} />
            <text x={(a.x + 2 * cx + b.x) / 4} y={(a.y + 2 * cy + b.y) / 4 - 4} textAnchor="middle">
              {edgeLabel(e)}
            </text>
          </g>
        );
      })}
      {m.nodes.map((n) => {
        const p = at.get(n.host);
        if (!p) return null;
        const line = nodeLine(n);
        const w = Math.max(n.host.length, line.length) * 7 + 24;
        return (
          <g key={n.host} className={"shNode" + (n.seen ? "" : " unseen")} data-node={n.host}>
            <rect x={p.x - w / 2} y={p.y - 22} width={w} height={44} rx={8} />
            <text x={p.x} y={p.y - 4} textAnchor="middle" className="shNodeName">
              {n.host}
            </text>
            <text x={p.x} y={p.y + 13} textAnchor="middle" className="shNodeLine">
              {line}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

// ---- the model step: a model another host shares

/** In the model step: each provider an online host shares with host, with its models; Use it makes it dun's model there. */
export function SharedModels({ host, onDone }: { host: string; onDone?: () => void }) {
  const [sh] = useShares(host, true);
  const [pick, setPick] = useState<string>("");
  const [model, setModel] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const offers = sharedModels(sh);
  if (offers.length === 0) return null;
  const save = (id: string) => {
    setBusy(true);
    setErr("");
    adoptSharedModel(host, id, model.trim())
      .then(() => store.refreshHosts().catch(() => {}))
      .then(() => {
        setPick("");
        onDone?.();
      })
      .catch((e) => setErr((e as Error).message))
      .finally(() => setBusy(false));
  };
  return (
    <ul className="msFound msShared" aria-label={`Models other hosts share with ${host}`}>
      {offers.map((o) => (
        <li key={o.id}>
          <span>
            {o.name} <span className="muted">· from {o.owner} · {[o.models?.length ? o.models.slice(0, 3).join(", ") + (o.models.length > 3 ? "…" : "") : "all its models", o.capUSD ? `cap ${usd(o.capUSD)}/day` : "", msWords(o.latencyMs)].filter(Boolean).join(" · ")}</span>
          </span>
          {pick !== o.id ? (
            <button
              className="linkish"
              onClick={() => {
                setPick(o.id);
                setModel(o.models?.[0] ?? "");
                setErr("");
              }}
              title={`Use ${o.name} from ${o.owner} on ${host}: it runs on ${o.owner}, with its key`}
            >
              Use it
            </button>
          ) : (
            <form
              className="msForm"
              onSubmit={(e) => {
                e.preventDefault();
                save(o.id);
              }}
            >
              {o.models?.length ? (
                <select aria-label="Model" value={model} onChange={(e) => setModel(e.target.value)}>
                  {o.models.map((x) => (
                    <option key={x}>{x}</option>
                  ))}
                </select>
              ) : (
                <input className="mono" aria-label="Model" value={model} onChange={(e) => setModel(e.target.value)} placeholder="model" required />
              )}
              <span className="msButtons">
                <button type="button" onClick={() => setPick("")}>
                  Cancel
                </button>
                <button type="submit" className="primary" disabled={busy || !model.trim()}>
                  {busy ? "Saving…" : "Use it"}
                </button>
              </span>
            </form>
          )}
        </li>
      ))}
      {err && (
        <li className="hostErr small" role="alert">
          {err}
        </li>
      )}
    </ul>
  );
}
