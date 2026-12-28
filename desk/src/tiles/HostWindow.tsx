// A window per host (docs/dun-acp.md "A window per host"; Carl's mockup,
// docs/mockups/hosts.html: "Nice. Very good"). Top to bottom: the header
// (name, address, how it is reached, uptime, today's spend; Terminal and
// Browser), dun-acp's version and its upgrade, Running (sessions working
// or waiting, background jobs), dun versions (each found, hideable, the
// star the default), Providers and MCP servers (a problem amber with its
// fix; each "shared with hz, mac", "this host only" or "from desktop",
// docs/mockups/routing.html), Offered to <host> (Use on <host>…), and
// Sessions (the rest, newest first). Under dun-acp's line, one line per
// kind of read of the host that failed (readfail.ts). An offline host keeps its last known
// state, faint, with Try now and Forget. The phone shows the same window
// as a screen, its sections folded to counts. Signals only: no borders,
// no chips; nothing opens by itself.

import { Fragment, useEffect, useState, type ReactNode } from "react";
import { openBrowser } from "../browser/open";
import { IconBrowser, IconTerminal } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import { openPrevious } from "../SessionList";
import { useHostLoops, useLogged } from "../recent";
import * as store from "../store";
import { openTerminal } from "../term/open";
import * as relayApp from "../relay/app";
import { openHost as openHostDetails, useHostStatus } from "../relay/hoststatus";
import { useFavorites } from "../nav/favorites";
import { navModel, navName, type NavSession } from "../nav/model";
import { StatusIcon } from "../nav/SessRows";
import { jobTime } from "./composer";
import { InstallDun } from "../agents/Agents";
import { agentNoZdr } from "../agents/zdr";
import { ChannelChoice, CopyCommand, InstallLine, useUpdates, type Updates } from "./Updates";
import { useReadFails } from "../readfail";
import { CHANNELS, newestWord } from "../updates";
import { ModelSetup } from "./ModelSetup";
import { ModelEdit } from "./ModelEdit";
import { addressOf, bridgeLine, hideAgent, hostFacts, hostSections, lastKnown, mcpWhere, mcpWords, reachWords, remember, sessionMeta, upgradeHost, upgradeWorkLine, uptimeText, type AgentRow, type HostFacts } from "./hostwin";
import type { HostInfo } from "../hosts";
import { openShare, openUse, useShares } from "./Shares";
import { bless, blessAgent, hostTerms, mcpRows, offeredRows, providerRows, type HostProvider, type ShareRow, type ZdrTerms } from "./shares";
import { isolationLine, isolationWords, type Isolation } from "./hostsec";

/** A /host provider row's ZDR answer; undefined from a /host that does not say. */
const termsOf = (p: HostProvider | undefined): ZdrTerms | undefined => (p?.zdr ? hostTerms(p) : undefined);
import "./hostwin.css";

const REFRESH_MS = 15_000;

/**
 * Hosts come and go: asked again every 15 seconds while the caller shows
 * (a host's window, the side navigation) and the page is visible. Returns a
 * refresh now, and whether one is on the way.
 */
export function useHostsRefresh(): [() => void, boolean] {
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const t = setInterval(() => document.visibilityState === "visible" && void store.refreshHosts().catch(() => {}), REFRESH_MS);
    return () => clearInterval(t);
  }, []);
  const refresh = () => {
    setBusy(true);
    store
      .refreshHosts()
      .catch((e) => store.toast(`Hosts: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  return [refresh, busy];
}

/** No host yet in the hostless app: the one thing to do, with its button. */
export function AddFirstHost() {
  return (
    <div className="addFirstHost">
      <p>No hosts yet. A host is a machine of yours that runs your agents: add one with a line to run on it, and approve it with your authenticator.</p>
      <button className="primary" onClick={() => store.openNewHost()}>
        Add a host
      </button>
    </div>
  );
}

const FACTS_MS = 15_000;
const SESSIONS_PAGE = 3;

/** host's /host, asked again every 15 s while shown and the page is visible. */
function useFacts(h: HostInfo | undefined): [HostFacts | null, (f: HostFacts) => void] {
  const [facts, setFacts] = useState<HostFacts | null>(() => (h ? (lastKnown(h.name)?.facts ?? null) : null));
  const name = h?.name ?? "";
  const up = !!h?.reachable;
  useEffect(() => {
    if (!name || !up) return;
    let live = true;
    const ask = () =>
      void hostFacts(name)
        .then((f) => live && setFacts(f))
        .catch(() => {});
    ask();
    const t = setInterval(() => document.visibilityState === "visible" && ask(), FACTS_MS);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [name, up]);
  return [facts, setFacts];
}

function useMinute(): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);
  return now;
}

/** Opens a row's session as the side bar does. */
function openRow(n: NavSession) {
  if (n.held) store.reopenSession(n.key);
  else if (n.l) openPrevious(n.l);
  else store.resumeSession(n.s.host, n.s.agent, n.s.id, n.s.cwd);
}

export function HostWindow({ host }: { host: string }) {
  const st = store.useStore((s) => s);
  const live = st.hosts.find((x) => x.name === host);
  const [facts, setFacts] = useFacts(live);
  const [sh, reloadShares] = useShares(host, !!live?.reachable);
  const logged = useLogged(st);
  const favs = useFavorites();
  const loops = useHostLoops();
  const now = useMinute();
  useHostsRefresh();
  const path = relayApp.useHostless((s) => s.hosts.find((x) => x.label === host)?.path);
  const status = useHostStatus(host);
  const u = useUpdates(live ?? { name: host, reachable: false, agents: [] });
  const fails = useReadFails(host);
  // The provider row whose Edit… is open (its key), else "": one at a time, opened only by a click.
  const [editing, setEditing] = useState("");
  useEffect(() => {
    if (live) remember(live, facts);
  }, [live, facts]);

  if (!live) {
    return (
      <div className="pane hw">
        <p className="muted">There is no host {host} any more: it was removed, or this desk no longer lists it.</p>
        <button onClick={() => store.openNewHost()}>Set up a host</button>
      </div>
    );
  }
  const down = !live.reachable || !!status?.down;
  const snap = down ? lastKnown(host) : undefined;
  const h = down && snap ? { ...snap.h, reachable: false } : live;
  const f = down ? (snap?.facts ?? facts) : facts;
  const m = navModel(st, logged, favs, loops, now);
  const sec = hostSections(h, m, now);
  const self = !!live.self || live.name === st.host;
  const meta = [addressOf(h, st.host), reachWords(h, st.host, path), !down && uptimeText(f?.started, now), sec.spend && `${sec.spend} today`].filter(Boolean).join(" · ");
  const phone = st.phone;
  const mine = [...sec.running, ...sec.rest];
  const names = new Map(mine.map((n) => [`${n.s.agent}/${n.s.id}`, navName(n)]));
  // dun's model now (the active provider's), to start its edit from, and said on that row.
  const dunNow = h.agents.find((a) => a.dun?.configured)?.dun;
  const prov = providerRows(f?.providers, sh).map((r) => (r.edit?.active && dunNow?.model && dunNow.provider === r.edit.provider ? { ...r, what: [`dun's model: ${dunNow.model}`, r.what].filter(Boolean).join(" · ") } : r));
  const edited = () => {
    setEditing("");
    void hostFacts(host)
      .then((x) => x && setFacts(x))
      .catch(() => {});
    void store.refreshHosts().catch(() => {});
  };
  const mcp = f ? mcpRows(f.mcp, sh, h.home, (a, id) => names.get(`${a}/${id}`)) : [];
  const offered = offeredRows(sh);
  const peers = sh ? sh.received.map((r) => r.host) : st.hosts.map((x) => x.name);
  const share = (r: ShareRow) =>
    openShare({
      owner: host,
      kind: r.kind,
      name: r.name,
      offer: sh?.offers.find((o) => o.kind === r.kind && o.name === r.name),
      terms: termsOf(f?.providers?.find((p) => p.name === r.name)),
      peers,
      system: !!sh?.system,
      onDone: reloadShares,
    });
  const use = (r: ShareRow) =>
    r.offered &&
    openUse({
      host,
      offer: r.offered,
      home: h.home,
      folders: [...new Set(mine.map((n) => n.s.cwd).filter(Boolean))],
      sessions: mine.map((n) => ({ key: `${n.s.agent}/${n.s.id}`, name: navName(n) })),
      onDone: reloadShares,
    });

  return (
    <div className={"pane hw" + (down ? " hwOff" : "")} aria-label={`Host ${host}`}>
      <div className="hwHead">
        <h3>{host}</h3>
        <span className="hwM">{meta}</span>
        <span className="grow" />
        {!down && (
          <span className="hwTools">
            <button className="navIconBtn" disabled={!h.home} aria-label={`Terminal on ${host}`} title={`Terminal on ${host}, in ${h.home || "its home"}`} onClick={() => openTerminal(host, h.home ?? "")}>
              <IconTerminal />
            </button>
            <button className="navIconBtn" aria-label={`Browser on ${host}`} title={`Browser on ${host}: its localhost is ${host}'s`} onClick={() => void openBrowser(host, "new")}>
              <IconBrowser />
            </button>
          </span>
        )}
      </div>
      {down ? <Offline host={host} seenAt={snap?.at} label={status?.label} detail={status?.detail || h.error} self={self} /> : <AcpLine h={h} u={u} facts={f} setFacts={setFacts} />}
      {!down &&
        fails.map((line) => (
          <p key={line} className="hwFail">
            {line}
          </p>
        ))}
      {!down && f?.isolation && <SecLine host={host} iso={f.isolation} />}
      <Section name="Running" count={sec.running.length + sec.jobs.length} open>
        {sec.running.length + sec.jobs.length === 0 && <p className="hwNone">Nothing is working or waiting here.</p>}
        {sec.running.map((n) => (
          <SessionRow key={n.key} n={n} now={now} />
        ))}
        {sec.jobs.map((j) => (
          <li key={j.key}>
            <button className="hwR" onClick={() => openRow(j.n)} title={`${j.job.cmd} · ${j.n.title}${j.job.step ? " · " + j.job.step : ""}`}>
              <IconJob />
              <span className="hwT">{j.job.cmd}</span>
              <span className="hwM">{["job", phone ? "" : navName(j.n), jobTime(j.job, now)].filter(Boolean).join(" · ")}</span>
            </button>
          </li>
        ))}
      </Section>
      <Section name={sec.allDun ? "dun versions" : "Agents"} count={sec.agents.length} open>
        {sec.agents.length === 0 && !down && <NoDun h={h} />}
        {sec.agents.map((r) => (
          <AgentLine key={r.a.name} h={h} r={r} u={u} phone={phone} disabled={down} onFacts={setFacts} />
        ))}
      </Section>
      {(f?.providers !== undefined || prov.length > 0) && (
        <Section name="Providers" count={prov.length} open={!phone}>
          {prov.length === 0 && <p className="hwNone">No provider for dun here.</p>}
          {prov.map((r) => (
            <Fragment key={r.key}>
              <ShareLine
                r={r}
                host={host}
                disabled={down}
                icon={<IconModel />}
                onShare={() => share(r)}
                onBless={(on) => bless(host, r.bless!.provider, on).then((p) => facts && p && setFacts({ ...facts, providers: facts.providers?.map((x) => (x.name === p.name ? p : x)) }))}
                onEdit={r.edit && editing !== r.key ? () => setEditing(r.key) : undefined}
              />
              {r.edit && editing === r.key && !down && (
                <li className="hwEdit">
                  <ModelEdit
                    host={host}
                    provider={r.edit.provider}
                    label={r.name}
                    peer={r.edit.peer}
                    keySet={r.edit.key}
                    shared={r.edit.shared}
                    model={r.edit.active && dunNow?.provider === r.edit.provider ? dunNow.model : undefined}
                    onDone={edited}
                    onCancel={() => setEditing("")}
                  />
                </li>
              )}
            </Fragment>
          ))}
        </Section>
      )}
      <Section name="MCP servers" count={mcp.length} open={!phone}>
        {f?.mcpError && (
          <li className="hwR warn">
            <IconPlug />
            <span className="hwT">mcp.json: {f.mcpError}</span>
            <button className="linkish" onClick={() => openMCP({ host })}>
              Fix it
            </button>
          </li>
        )}
        {!f && <p className="hwNone">{down ? "Not known: the host was not seen up here." : "This host's dun-acp does not say (an older one)."}</p>}
        {f && mcp.length === 0 && !f.mcpError && (
          <p className="hwNone">
            None for every session here.{" "}
            <button className="linkish" disabled={down} onClick={() => openMCP({ host })}>
              Add one
            </button>
          </p>
        )}
        {mcp.map((r) => (
          <ShareLine key={r.key} r={r} host={host} disabled={down} icon={<IconPlug />} onShare={() => share(r)} onOpen={() => openMCP({ host })} />
        ))}
      </Section>
      {offered.length > 0 && (
        <Section name={`Offered to ${host}`} count={offered.length} open>
          {offered.map((r) => (
            <ShareLine key={r.key} r={r} host={host} disabled={down} icon={r.kind === "provider" ? <IconModel /> : <IconPlug />} onUse={() => use(r)} />
          ))}
        </Section>
      )}
      <RestSection rest={sec.rest} now={now} open={!phone} />
    </div>
  );
}

/** dun-acp's version, up to date, or (amber) an upgrade ready: What changed left, Upgrade <host> right, and what happens to running work. */
function AcpLine({ h, u, facts, setFacts }: { h: HostInfo; u: Updates; facts: HostFacts | null; setFacts: (f: HostFacts) => void }) {
  const [why, setWhy] = useState(false);
  const [busy, setBusy] = useState(false);
  const s = u.ans?.self;
  const ver = s?.current || h.version || "";
  if (!s || s.state !== "available") {
    const word = !s ? "" : s.state === "current" ? "up to date" : s.state === "newer" ? `newer than the ${newestWord(s.channel)}` : !s.release && s.channel !== "unstable" ? "a development build" : "";
    return (
      <div className="hwAcp">
        dun-acp {ver.replace(/^dun-acp /, "")}
        {word && <span className="hwFaint"> · {word}</span>}
        {s?.lastError && <span className="hostErr"> · the last update failed: {s.lastError}</span>}
        {s?.canChannel && (
          <>
            {" "}
            <ChannelChoice id="self" what="dun-acp" channel={s.channel} u={u} />
          </>
        )}
      </div>
    );
  }
  const waiting = facts?.upgrade?.state === "waiting";
  const upgrade = () => {
    setBusy(true);
    upgradeHost(h.name)
      .then(setFacts)
      .catch((e) => store.toast(`Upgrade ${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  return (
    <>
      <div className="hwAcp warn">
        <span>
          dun-acp {s.current} → {s.latest} is ready
        </span>
        <span className="grow" />
        {u.ans?.summary && (
          <button className="hwQuiet" aria-expanded={why} onClick={() => setWhy(!why)}>
            What changed
          </button>
        )}
        {s.canRun && facts ? (
          <button className="primary" disabled={busy || waiting} onClick={upgrade}>
            {waiting ? "Waiting for the turns…" : `Upgrade ${h.name}`}
          </button>
        ) : s.canRun ? (
          <button className="primary" disabled={u.busy} onClick={() => u.act("self")}>
            Upgrade {h.name}
          </button>
        ) : (
          s.command && <CopyCommand cmd={s.command} />
        )}
      </div>
      {why && <p className="hwWhy">{u.ans?.summary}</p>}
      <p className="hwNote">{facts ? upgradeWorkLine(facts.turns, s.latest ?? "") : `Upgrades dun-acp to ${s.latest}; it restarts, and a turn in flight is cut (the session comes back from its log).`}</p>
      {facts?.upgrade?.state === "failed" && <p className="hostErr small">The upgrade did not start: {facts.upgrade.error}</p>}
    </>
  );
}

function Offline({ host, seenAt, label, detail, self }: { host: string; seenAt?: number; label?: string; detail?: string; self: boolean }) {
  const [busy, setBusy] = useState(false);
  const when = seenAt ? new Date(seenAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  const tryNow = () => {
    setBusy(true);
    const mb = relayApp.hostByLabel(host)?.ref.mailbox;
    Promise.allSettled([relayApp.active() ? relayApp.retryHost(mb) : Promise.resolve(), store.refreshHosts(true)]).finally(() => setBusy(false));
  };
  return (
    <div className="hwAcp hwOffLine" role="status">
      <span title={[label, detail].filter(Boolean).join(". ")}>{when ? `offline · last seen ${when}` : label || "offline"}</span>
      <span className="grow" />
      {!self && (
        <button className="hwQuiet" onClick={() => openHostDetails(host, relayApp.active() ? "remove" : "unlist")} title={`Take ${host} off this desk's hosts`}>
          Forget
        </button>
      )}
      <button className="primary" disabled={busy} onClick={tryNow}>
        {busy ? "Trying…" : "Try now"}
      </button>
    </div>
  );
}

/** One line: which user it runs as, its folders, and Security… (tiles/HostSecurity.tsx). */
function SecLine({ host, iso }: { host: string; iso: Isolation }) {
  return (
    <div className="hwAcp">
      <button className="hwSecLine" onClick={() => store.openHostSec(host)} title={isolationWords(iso)}>
        {isolationLine(iso)} · Security…
      </button>
    </div>
  );
}

export function Section({ name, count, open: start, children }: { name: string; count: number; open: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(start);
  return (
    <section className={"hwSec" + (open ? " open" : "")} aria-label={name}>
      <button className="hwHd" aria-expanded={open} onClick={() => setOpen(!open)}>
        <svg className="hwChev" width={12} height={12} viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth={1.8} aria-hidden>
          <path d="M6 4l4 4-4 4" />
        </svg>
        <span>{name}</span>
        <span className="hwK">{count}</span>
      </button>
      {open && <ul className="hwList">{children}</ul>}
    </section>
  );
}

function SessionRow({ n, now }: { n: NavSession; now: number }) {
  return (
    <li>
      <button className="hwR" onClick={() => openRow(n)} title={[n.title, n.line, `${n.s.agent} @ ${n.s.host}`].filter(Boolean).join(" · ")}>
        <StatusIcon activity={n.activity} />
        <span className="hwT">{navName(n)}</span>
        <span className={"hwM" + (n.activity === "waiting" ? " warn" : "")}>{sessionMeta(n, now)}</span>
      </button>
    </li>
  );
}

function RestSection({ rest, now, open }: { rest: NavSession[]; now: number; open: boolean }) {
  const [shown, setShown] = useState(SESSIONS_PAGE);
  return (
    <Section name="Sessions" count={rest.length} open={open}>
      {rest.length === 0 && <p className="hwNone">No other sessions here.</p>}
      {rest.slice(0, shown).map((n) => (
        <SessionRow key={n.key} n={n} now={now} />
      ))}
      {rest.length > shown && (
        <li>
          <button className="hwMore" onClick={() => setShown(shown + 20)}>
            {rest.length - shown} more
          </button>
        </li>
      )}
    </Section>
  );
}

/** One found dun: what and where, the star (the default), its sessions, and the switch (shown in New session, or hidden). */
function AgentLine({ h, r, u, phone, disabled, onFacts }: { h: HostInfo; r: AgentRow; u: Updates; phone: boolean; disabled: boolean; onFacts: (f: HostFacts) => void }) {
  const [busy, setBusy] = useState(false);
  const [setup, setSetup] = useState(false);
  const upd = u.ans?.installs.find((x) => x.id === r.a.name);
  const star = () => {
    if (r.default || r.hidden) return;
    setBusy(true);
    store
      .setDefaultAgent(h.name, r.a.name)
      .catch((e) => store.toast(`Default on ${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  const flip = () => {
    setBusy(true);
    hideAgent(h.name, r.a.name, !r.hidden)
      .then((f) => {
        onFacts(f);
        return store.refreshHosts();
      })
      .catch((e) => store.toast(`${r.what} on ${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  const shown = !r.hidden;
  // Its sessions run an older dun than the one installed: Restart moves them now.
  const bl = bridgeLine(r.a);
  const follow = () => {
    setBusy(true);
    store
      .followBridges(h.name, r.a.name)
      .catch((e) => store.toast(`Restart ${r.what} on ${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  // An agent other than dun: its no-ZDR mark, and Bless (asked first, in
  // the row: Cancel left, Bless right) or Unbless (at once).
  const z = agentNoZdr(r.a);
  const [asking, setAsking] = useState(false);
  const doBless = (on: boolean) => {
    setBusy(true);
    blessAgent(h.name, r.a.name, on)
      .then(() => {
        setAsking(false);
        return store.refreshHosts();
      })
      .catch((e) => store.toast(`${r.what} on ${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  if (asking && z)
    return (
      <li className="hwRow hwBlessAsk" role="alertdialog" aria-label={`Bless ${r.what}`}>
        <span className="hwT">Bless {r.what}: it starts without asking, without zero data retention, marked "no ZDR · blessed".</span>
        <span className="hwActs">
          <button type="button" className="hwShare shown" onClick={() => setAsking(false)}>
            Cancel
          </button>
          <button type="button" className="hwShare shown primary" disabled={busy} onClick={() => doBless(true)}>
            Bless
          </button>
        </span>
      </li>
    );
  return (
    <li className={"hwAg" + (r.hidden ? " off" : "")}>
      <div className="hwR">
        <IconAgent />
        <span className="hwT" title={[r.a.label, r.a.path].filter(Boolean).join("\n")}>
          {phone ? r.what.replace(/^dun /, "") : r.what}
          {!phone && (r.where || r.hidden) && <i> · {[r.where, r.hidden && "hidden"].filter(Boolean).join(" · ")}</i>}
          {z && <span className="cNoZdr"> · {z.mark}</span>}{" "}
          <button className={"hwStar" + (r.default ? " on" : "")} disabled={disabled || busy || r.hidden} onClick={star} aria-pressed={r.default} aria-label={r.default ? `${r.what}: New session starts with it` : `Make ${r.what} the default`} title={r.default ? "New session starts with it" : r.hidden ? "Show it first" : "Make it the default"}>
            ★
          </button>
        </span>
        <span className="hwM">
          {r.needsModel ? (
            <button className="linkish warn" disabled={disabled} onClick={() => setSetup(!setup)}>
              needs a model
            </button>
          ) : (
            !phone && r.sessions > 0 && `${r.sessions} session${r.sessions === 1 ? "" : "s"}`
          )}
        </span>
        {z && (
          <button
            className="hwShare"
            disabled={disabled || busy}
            onClick={() => (z.blessed ? doBless(false) : setAsking(true))}
            aria-label={`${z.blessed ? "Unbless" : "Bless"} ${r.what}`}
            title={z.blessed ? "Back to the normal rules: each start is asked about first" : "Let it start without asking, without ZDR"}
          >
            {z.blessed ? "Unbless" : "Bless"}
          </button>
        )}
        <button className={"hwTg" + (shown ? " on" : "")} role="switch" aria-checked={shown} disabled={disabled || busy || (r.default && shown)} onClick={flip} aria-label={`${r.what} in New session`} title={shown ? (r.default ? "The default is always offered: star another to hide it" : "Shown: New session offers it") : "Hidden: New session does not offer it; its sessions stay"} />
      </div>
      {bl && (
        <span className="hwFaint small">
          {bl} ·{" "}
          <button className="linkish" disabled={disabled || busy} onClick={follow} title={(r.a.bridges?.waiting ?? 0) > 0 ? "Moves its sessions to the installed dun now; one in a turn moves when the turn ends" : "Moves its sessions to the installed dun now"}>
            Restart
          </button>
        </span>
      )}
      {upd && <InstallLine x={upd} u={u} />}
      {upd?.canChannel && <ChannelChoice id={upd.id} what={r.what} channel={upd.channel} u={u} />}
      {upd?.origin === "managed" && <span className="hwFaint small">follows dun-acp's channel ({CHANNELS.find(([c]) => c === upd.channel)?.[1] ?? "Release"})</span>}
      {setup && r.needsModel && (
        <>
          <p className="hwNote">dun has no model on {h.name}: nothing it starts can work until it has one.</p>
          <ModelSetup host={h.name} onDone={() => setSetup(false)} onCancel={() => setSetup(false)} />
        </>
      )}
    </li>
  );
}

/**
 * A Providers, MCP servers or Offered row: the name and its faint words,
 * the right side (shared with whom and today's use, or where it comes
 * from, its scope, mode and latency; faint while the owner is offline),
 * and on hover Share… (the owner's) or, always, Use on <host>…. A provider
 * a blessing means something on has Bless (asked first, in the row: Cancel
 * left, Bless right) or Unbless (at once: it restores the normal rules).
 * A provider of dun's has Edit…: its model, URL or key (ModelEdit.tsx, in
 * a line under the row; another host's: its model only).
 */
function ShareLine({
  r,
  host,
  icon,
  disabled,
  onShare,
  onUse,
  onOpen,
  onBless,
  onEdit,
}: {
  r: ShareRow;
  host: string;
  icon: ReactNode;
  disabled: boolean;
  onShare?: () => void;
  onUse?: () => void;
  onOpen?: () => void;
  onBless?: (on: boolean) => Promise<unknown>;
  onEdit?: () => void;
}) {
  const [asking, setAsking] = useState(false);
  const [blessErr, setBlessErr] = useState("");
  const doBless = (on: boolean) => {
    setBlessErr("");
    onBless?.(on)
      .then(() => setAsking(false))
      .catch((e) => setBlessErr((e as Error).message));
  };
  if (asking && r.bless)
    return (
      <li className="hwRow hwBlessAsk" role="alertdialog" aria-label={`Bless ${r.name}`}>
        <span className="hwT">
          Bless {r.name}: its models without zero data retention run without asking, marked "no ZDR · blessed".{blessErr && <i className="warn"> {blessErr}</i>}
        </span>
        <span className="hwActs">
          <button type="button" className="hwShare shown" onClick={() => setAsking(false)}>
            Cancel
          </button>
          <button type="button" className="hwShare shown primary" onClick={() => doBless(true)}>
            Bless
          </button>
        </span>
      </li>
    );
  let meta = r.meta;
  let warn = false;
  let what = r.what;
  let tip = r.faint ? "Its owner is offline: calls fail until it is back; nothing switches by itself." : "";
  if (r.mcp) {
    const w = mcpWords(r.mcp);
    if (w.problem) {
      meta = w.fix ?? w.word;
      warn = true;
    } else if (!r.mcp.on || r.mcp.state === "off") meta = "off";
    else if (!meta) meta = w.word;
    if (!what) what = mcpWhere(r.mcp);
    tip = [tip, r.mcp.description, r.mcp.error, r.mcp.tools ? `${r.mcp.tools} tools` : ""].filter(Boolean).join("\n") || `${r.mcp.id}: its settings`;
  }
  const inner = (
    <>
      {icon}
      <span className="hwT">
        {r.name} {what && <i>· {what}</i>}
      </span>
      <span className={"hwM" + (warn ? " warn" : "")}>{meta}</span>
    </>
  );
  return (
    <li className="hwRow">
      {onOpen ? (
        <button className={"hwR" + (r.faint ? " faint" : "")} disabled={disabled} onClick={onOpen} title={tip}>
          {inner}
        </button>
      ) : (
        <div className={"hwR" + (r.faint ? " faint" : "")} title={tip || undefined}>
          {inner}
        </div>
      )}
      <span className="hwActs">
        {r.bless && onBless && (
          <button
            className="hwShare"
            disabled={disabled}
            onClick={() => (r.bless!.blessed ? doBless(false) : setAsking(true))}
            aria-label={`${r.bless.blessed ? "Unbless" : "Bless"} ${r.name}`}
            title={r.bless.blessed ? "Back to the normal rules: a model without ZDR is asked about first" : "Let its models without ZDR run without asking"}
          >
            {r.bless.blessed ? "Unbless" : "Bless"}
          </button>
        )}
        {r.share && onShare ? (
          <button className="hwShare" disabled={disabled} onClick={onShare} aria-label={`Share ${r.name}…`}>
            Share…
          </button>
        ) : r.offered && onUse ? (
          <button className="hwShare shown" disabled={disabled} onClick={onUse}>
            Use on {host}…
          </button>
        ) : null}
        {onEdit && (
          <button className="hwShare" disabled={disabled} onClick={onEdit} aria-label={`Edit ${r.name}…`} title={r.edit?.peer ? "Its model: the URL and key are its owner's" : "Its model, URL or key"}>
            Edit…
          </button>
        )}
      </span>
    </li>
  );
}

/** The host has no dun: install it (dun-acp fetches dun's signed release), or what was found instead. */
function NoDun({ h }: { h: HostInfo }) {
  return (
    <li className="hwNone">
      No dun found on {h.name}. <InstallDun h={h} quiet />
    </li>
  );
}

// ---- icons (the mockup's)

const sm = { className: "hwBi", width: 13, height: 13, viewBox: "0 0 16 16", fill: "none", stroke: "currentColor", strokeWidth: 1.8, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function IconAgent() {
  return (
    <svg {...sm}>
      <rect x="3" y="4" width="10" height="9" rx="2" />
      <path d="M8 2v2M6 8h.01M10 8h.01" />
    </svg>
  );
}

function IconJob() {
  return (
    <svg {...sm}>
      <path d="M3 4h10M3 8h6M3 12h8" />
    </svg>
  );
}

function IconModel() {
  return (
    <svg {...sm}>
      <path d="M5.5 6.5a2.5 2.5 0 0 1 5 0M4.5 7h7l1 6h-9z" />
    </svg>
  );
}

function IconPlug() {
  return (
    <svg {...sm} viewBox="0 0 24 24">
      <path d="M9 3v5M15 3v5M7 8h10v3a5 5 0 0 1-10 0zM12 16v5" />
    </svg>
  );
}
