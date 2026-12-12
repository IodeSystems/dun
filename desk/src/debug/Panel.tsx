// The debug panel (Ctrl K "Debug panel"; docs/dun-acp.md "The debug panel"):
// Overview (what is flagged), Network, Rendering, Timings, Errors, from
// the recorder's report (report.ts). It draws in a React root of its own
// (DebugTile.tsx), so its own renders are not in the counts it shows, and
// it reads the recorder at most twice a second, never on the recorder's
// events: it must not cause what it measures.

import { useEffect, useState } from "react";
import type { DebugReport } from "./report";
import type { Flag } from "./recorder";
import { IDLE_LOOP, SLOW_MS } from "./recorder";
import { sendErrors, setSendErrors, info, type Info } from "./reports";

export const TABS = ["Overview", "Network", "Rendering", "Timings", "Errors"] as const;
export type Tab = (typeof TABS)[number];

export interface PanelProps {
  /** The report now (the page's, or the desk's for a pop-out). */
  snap: () => DebugReport | null;
  /** Subscribes to new reports; returns the unsubscribe (the pop-out's channel), else the panel polls snap. */
  watch?: (f: () => void) => () => void;
  clear: () => void;
  copy: (r: DebugReport) => Promise<void>;
  download: (r: DebugReport) => void;
  bug: (r: DebugReport | null) => void;
}

export const REFRESH_MS = 500;

const ms = (n: number | undefined) => (n === undefined ? "—" : n < 10 ? `${n.toFixed(1)} ms` : n < 10_000 ? `${Math.round(n)} ms` : `${(n / 1000).toFixed(1)} s`);
const bytes = (n: number | null | undefined) => (n == null ? "—" : n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`);
const at = (t: number) => `${(t / 1000).toFixed(1)}s`;

export function Panel(p: PanelProps) {
  const [tab, setTab] = useState<Tab>(() => (sessionStorage.getItem("dun-acp.debug.tab") as Tab) || "Overview");
  const [r, setR] = useState<DebugReport | null>(() => p.snap());
  const [note, setNote] = useState("");
  useEffect(() => {
    const refresh = () => document.visibilityState === "visible" && setR(p.snap());
    if (p.watch) return p.watch(refresh);
    const t = setInterval(refresh, REFRESH_MS);
    return () => clearInterval(t);
  }, [p]);
  const pick = (t: Tab) => {
    setTab(t);
    sessionStorage.setItem("dun-acp.debug.tab", t);
  };
  const flash = (s: string) => {
    setNote(s);
    setTimeout(() => setNote(""), 2500);
  };
  if (!r) return <div className="dbg pane muted">Waiting for the desk's recorder…</div>;
  const red = r.flags.filter((f) => f.level === "red").length;
  const amber = r.flags.length - red;
  return (
    <div className="dbg">
      <div className="dbgBar">
        <div role="tablist" aria-label="Debug" className="dbgTabs">
          {TABS.map((t) => (
            <button key={t} role="tab" aria-selected={t === tab} className={"dbgTab" + (t === tab ? " on" : "")} onClick={() => pick(t)}>
              {t}
              {t === "Overview" && r.flags.length > 0 && <span className={"dbgCount " + (red ? "red" : "amber")}>{red || amber}</span>}
              {t === "Errors" && r.errors.length > 0 && <span className="dbgCount red">{r.errors.reduce((a, e) => a + e.count, 0)}</span>}
            </button>
          ))}
        </div>
        <span className="grow" />
        {note && (
          <span className="small muted" role="status">
            {note}
          </span>
        )}
        <button className="tbtn" onClick={p.clear} title="Forget what was recorded so far">
          Clear
        </button>
        <button className="tbtn" onClick={() => void p.copy(r).then(() => flash("Copied"), (e) => flash(String(e?.message ?? e)))} title="The redacted report, as JSON, to the clipboard">
          Copy report
        </button>
        <button className="tbtn" onClick={() => p.download(r)} title="The redacted report as a JSON file">
          Download report (JSON)
        </button>
        <button className="tbtn primary" onClick={() => p.bug(r)}>
          Report a bug
        </button>
      </div>
      <div className="dbgBody" role="tabpanel" aria-label={tab}>
        {tab === "Overview" ? <Overview r={r} /> : tab === "Network" ? <Network r={r} /> : tab === "Rendering" ? <Rendering r={r} /> : tab === "Timings" ? <Timings r={r} /> : <Errors r={r} />}
      </div>
    </div>
  );
}

function Flags({ flags }: { flags: Flag[] }) {
  if (!flags.length) return <p className="dbgOk">Nothing flagged: no render loop, no reconnect loop, no slow requests, no errors.</p>;
  return (
    <ul className="dbgFlags">
      {flags.map((f) => (
        <li key={f.id} className={f.level} data-flag={f.id}>
          <span className={"dbgDot " + f.level} aria-label={f.level} />
          {f.text}
        </li>
      ))}
    </ul>
  );
}

function Figure({ label, value, bad, title }: { label: string; value: string; bad?: "red" | "amber" | false; title?: string }) {
  return (
    <div className={"dbgFig" + (bad ? " " + bad : "")} title={title}>
      <div className="dbgFigV">{value}</div>
      <div className="dbgFigL">{label}</div>
    </div>
  );
}

function Overview({ r }: { r: DebugReport }) {
  const n = r.network;
  const failed = n.requests.filter((q) => !q.status || q.status >= 500).length;
  const idleBad = r.rendering.idleSeconds >= 3 && r.rendering.idleCommitsPerSec > IDLE_LOOP;
  return (
    <>
      <Flags flags={r.flags} />
      <div className="dbgFigs">
        <Figure label="commits/s" value={String(r.rendering.commitsPerSec)} title="React commits a second, the last 5 s (the panel's own not counted)" />
        <Figure label="idle commits/s" value={String(r.rendering.idleCommitsPerSec)} bad={idleBad && "red"} title={`Commits a second in seconds nothing came in: ~0 when healthy; over ${IDLE_LOOP} is a render loop`} />
        <Figure label="frames in/s" value={String(n.framesPerSec.in)} />
        <Figure label="frames out/s" value={String(n.framesPerSec.out)} />
        <Figure label="requests" value={String(n.requests.length)} />
        <Figure label="failed" value={String(failed)} bad={failed > 0 && "amber"} />
        <Figure label="sockets open" value={String(n.sockets.reduce((a, s) => a + s.open, 0))} />
        <Figure label="errors" value={String(r.errors.filter((e) => e.kind !== "console.warn").reduce((a, e) => a + e.count, 0))} bad={r.errors.some((e) => e.kind !== "console.warn") && "red"} />
      </div>
      <h4>Context</h4>
      <table className="dbgTable kv">
        <tbody>
          <tr>
            <th>Desk build</th>
            <td className="mono">{r.context.desk || "—"}</td>
          </tr>
          <tr>
            <th>{r.context.hostless ? "App" : "Gateway"}</th>
            <td className="mono">{r.context.serving || "—"}</td>
          </tr>
          {r.context.hosts.map((h) => (
            <tr key={h.name}>
              <th>Host {h.name}</th>
              <td className="mono">
                {h.version || "—"}
                {!h.reachable && " (unreachable)"}
                {h.agents.map((a) => ` · ${a.name} ${a.version}`).join("")}
              </td>
            </tr>
          ))}
          <tr>
            <th>Display</th>
            <td>
              {r.context.display}, {r.context.window}
            </td>
          </tr>
          <tr>
            <th>Browser</th>
            <td className="mono small">{r.context.ua}</td>
          </tr>
        </tbody>
      </table>
    </>
  );
}

function Network({ r }: { r: DebugReport }) {
  const n = r.network;
  const reqs = n.requests.slice(-200).reverse();
  return (
    <>
      {n.tunnels.length > 0 && (
        <>
          <h4>Tunnels (end-to-end: local on loopback, direct over WebRTC, or through the relay)</h4>
          <table className="dbgTable">
            <thead>
              <tr>
                <th>Host</th>
                <th>State</th>
                <th>Path</th>
                <th>Loopback</th>
                <th>WebRTC</th>
                <th>Handshake</th>
                <th>Changes</th>
                <th>Why</th>
              </tr>
            </thead>
            <tbody>
              {n.tunnels.map((t) => (
                <tr key={t.label}>
                  <td className="mono">{t.label}</td>
                  <td className={t.state === "open" ? "ok" : "amber"}>{t.state}</td>
                  <td>{t.path}</td>
                  <td>{t.direct}</td>
                  <td className="small">{t.webrtc}</td>
                  <td className="num">{Object.entries(t.handshakeMs).map(([k, v]) => `${k} ${Math.round(v)} ms`).join(", ") || "—"}</td>
                  <td className="num">{t.changes}</td>
                  <td className="small">{t.why}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
      <h4>
        Sockets <span className="muted small">frames in {n.framesPerSec.in}/s, out {n.framesPerSec.out}/s</span>
      </h4>
      <table className="dbgTable">
        <thead>
          <tr>
            <th>Kind</th>
            <th>URL</th>
            <th className="num">Open</th>
            <th className="num">Opens</th>
            <th className="num">In</th>
            <th className="num">Out</th>
            <th>Last close</th>
          </tr>
        </thead>
        <tbody>
          {n.sockets.map((s) => (
            <tr key={s.kind + s.url} className={s.opens > 3 ? "amber" : ""}>
              <td>{s.kind}</td>
              <td className="mono">{s.url}</td>
              <td className="num">{s.open}</td>
              <td className="num">{s.opens}</td>
              <td className="num">
                {s.inFrames} · {bytes(s.inBytes)}
              </td>
              <td className="num">
                {s.outFrames} · {bytes(s.outBytes)}
              </td>
              <td className="small">{s.lastClose ?? ""}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {n.retries.length > 0 && (
        <>
          <h4>Retries and backoffs</h4>
          <table className="dbgTable">
            <tbody>
              {n.retries
                .slice(-30)
                .reverse()
                .map((x, i) => (
                  <tr key={i}>
                    <td className="num">{at(x.t)}</td>
                    <td className="mono">{x.what}</td>
                    <td className="num">in {ms(x.delayMs)}</td>
                    <td className="small">{x.why}</td>
                  </tr>
                ))}
            </tbody>
          </table>
        </>
      )}
      <h4>Requests ({n.requests.length}, newest first)</h4>
      <table className="dbgTable" data-table="requests">
        <thead>
          <tr>
            <th className="num">At</th>
            <th>Via</th>
            <th>Method</th>
            <th>Path</th>
            <th className="num">Status</th>
            <th className="num">Time</th>
            <th className="num">Size</th>
          </tr>
        </thead>
        <tbody>
          {reqs.map((q, i) => (
            <tr key={i} className={!q.status || q.status >= 500 ? "red" : q.status >= 400 ? "amber" : q.ms >= SLOW_MS ? "amber" : ""}>
              <td className="num">{at(q.t)}</td>
              <td>{q.via}</td>
              <td>{q.method}</td>
              <td className="mono">{q.path}</td>
              <td className="num">{q.status || q.error || "failed"}</td>
              <td className="num">{ms(q.ms)}</td>
              <td className="num">{bytes(q.bytes)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}

/** The last minute's commits a second, as bars; a second with nothing coming in is drawn red when it committed. */
function Spark({ secs }: { secs: DebugReport["rendering"]["seconds"] }) {
  const max = Math.max(5, ...secs.map((s) => s.commits));
  const w = 4;
  return (
    <svg className="dbgSpark" width={60 * w} height={40} role="img" aria-label="Commits a second, the last minute">
      {secs.map((s, i) => {
        const h = Math.max(s.commits ? 1 : 0, Math.round((s.commits / max) * 38));
        return <rect key={s.sec} x={(60 - secs.length + i) * w} y={40 - h} width={w - 1} height={h} className={s.inputs === 0 && s.commits > 0 ? "idle" : ""} />;
      })}
    </svg>
  );
}

function Rendering({ r }: { r: DebugReport }) {
  const g = r.rendering;
  const idleBad = g.idleSeconds >= 3 && g.idleCommitsPerSec > IDLE_LOOP;
  return (
    <>
      <div className="dbgFigs">
        <Figure label="commits/s" value={String(g.commitsPerSec)} />
        <Figure label="idle commits/s" value={String(g.idleCommitsPerSec)} bad={idleBad && "red"} title={`Of the last ${g.idleSeconds} seconds nothing came in`} />
        <Figure label="commits" value={String(g.totalCommits)} />
        <Figure label="transcript mutations/s" value={String(g.mutationsPerSec)} />
        <Figure label="long tasks" value={String(g.longTasks.length)} bad={g.longTasks.length >= 5 && "amber"} />
        <Figure label="layout shift" value={String(g.layoutShift)} bad={g.layoutShift > 0.25 && "amber"} />
      </div>
      <h4>
        Commits a second, the last minute <span className="muted small">(red: a second nothing came in)</span>
      </h4>
      <Spark secs={g.seconds} />
      <h4>By pane (the panel's own not counted)</h4>
      <table className="dbgTable" data-table="components">
        <thead>
          <tr>
            <th>Pane</th>
            <th className="num">Commits</th>
            <th className="num">Per s</th>
            <th className="num">Render total</th>
            <th className="num">Longest</th>
          </tr>
        </thead>
        <tbody>
          {g.components.map((c) => (
            <tr key={c.id} data-comp={c.id}>
              <td>{c.id}</td>
              <td className="num">{c.commits}</td>
              <td className="num">{c.perSec}</td>
              <td className="num">{ms(c.ms)}</td>
              <td className="num">{ms(c.maxMs)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {g.longTasks.length > 0 && (
        <>
          <h4>Long tasks</h4>
          <p className="small mono">
            {g.longTasks
              .slice(-20)
              .map((t) => `${at(t.t)} ${Math.round(t.ms)} ms`)
              .join(" · ")}
          </p>
        </>
      )}
    </>
  );
}

function Timings({ r }: { r: DebugReport }) {
  const t = r.timings;
  return (
    <>
      <table className="dbgTable kv">
        <tbody>
          <tr>
            <th>First byte</th>
            <td className="num">{ms(t.page.ttfbMs)}</td>
          </tr>
          <tr>
            <th>DOM ready</th>
            <td className="num">{ms(t.page.domContentLoadedMs)}</td>
          </tr>
          <tr>
            <th>Page loaded</th>
            <td className="num">
              {ms(t.page.loadMs)} · {bytes(t.page.transferBytes)}
            </td>
          </tr>
          <tr>
            <th>First session shown</th>
            <td className="num">{ms(t.firstSessionRenderMs)}</td>
          </tr>
        </tbody>
      </table>
      <h4>Sessions</h4>
      {t.sessions.length === 0 ? (
        <p className="muted small">No session started or prompted since the page loaded.</p>
      ) : (
        <table className="dbgTable" data-table="sessions">
          <thead>
            <tr>
              <th>Session</th>
              <th className="num">session/new</th>
              <th className="num">First update</th>
              <th>dun's startup</th>
              <th className="num">Turns</th>
              <th className="num">Prompt → first chunk</th>
              <th className="num">Last turn</th>
            </tr>
          </thead>
          <tbody>
            {t.sessions.map((s) => {
              const last = s.turns[s.turns.length - 1];
              const firsts = s.turns.map((x) => x.firstChunkMs).filter((x): x is number => x !== undefined);
              return (
                <tr key={s.key}>
                  <td className="mono">{s.key}</td>
                  <td className="num">{ms(s.newMs)}</td>
                  <td className="num">{ms(s.firstUpdateMs)}</td>
                  <td className="small">{s.startup ? (s.startup.done ? s.startup.summary ?? ms(s.startup.elapsedMs) : `${s.startup.running ?? "…"} ${ms(s.startup.elapsedMs)}`) : <span className="muted">— (an older dun sends none)</span>}</td>
                  <td className="num">{s.turns.length}</td>
                  <td className="num">{firsts.length ? `${ms(firsts[firsts.length - 1])} (avg ${ms(firsts.reduce((a, b) => a + b, 0) / firsts.length)})` : "—"}</td>
                  <td className="num">{ms(last?.totalMs)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      {t.sessions.some((s) => s.turn) && (
        <>
          <h4>Last turn's preparation (dun)</h4>
          {t.sessions
            .filter((s) => s.turn)
            .map((s) => (
              <p key={s.key} className="small">
                <span className="mono">{s.key}</span>: {s.turn!.done ? s.turn!.summary : `${s.turn!.running} ${ms(s.turn!.elapsedMs)}`}
              </p>
            ))}
        </>
      )}
    </>
  );
}

function Errors({ r }: { r: DebugReport }) {
  const [send, setSend] = useState(sendErrors);
  const [inf, setInf] = useState<Info | null>(null);
  useEffect(() => {
    void info().then(setInf, () => setInf({ available: false }));
  }, []);
  return (
    <>
      <label className="dbgSend">
        <input
          type="checkbox"
          checked={send}
          onChange={(e) => {
            setSendErrors(e.target.checked);
            setSend(e.target.checked);
          }}
        />
        Send uncaught errors to {inf?.available ? inf.label || "the issue tracker" : "the issue tracker"}{" "}
        <span className="muted small">{inf === null ? "" : inf.available ? "" : "(none is set up here: errors stay in this panel)"}</span>
      </label>
      {r.errors.length === 0 ? (
        <p className="dbgOk">No errors or warnings since the page loaded.</p>
      ) : (
        <table className="dbgTable" data-table="errors">
          <thead>
            <tr>
              <th className="num">At</th>
              <th>Kind</th>
              <th className="num">×</th>
              <th>Message</th>
            </tr>
          </thead>
          <tbody>
            {r.errors
              .slice()
              .reverse()
              .map((e, i) => (
                <tr key={i} className={e.kind === "console.warn" ? "amber" : "red"}>
                  <td className="num">{at(e.t)}</td>
                  <td>{e.kind}</td>
                  <td className="num">{e.count}</td>
                  <td>
                    <div>{e.message}</div>
                    {e.stack && (
                      <details>
                        <summary className="small muted">stack</summary>
                        <pre className="small">{e.stack}</pre>
                      </details>
                    )}
                  </td>
                </tr>
              ))}
          </tbody>
        </table>
      )}
    </>
  );
}
