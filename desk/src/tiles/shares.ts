// Sharing providers and MCP servers between hosts, as data (docs/dun-acp.md
// "Sharing between hosts"; Carl's mockup, docs/mockups/routing.html): what
// the gateway's GET /shares says, the words each host window's rows say
// with it, the Share… and Use… dialogs' forms checked into the bodies the
// gateway takes, and the Map's nodes and edges. Pure, so all of it is
// tested without a page.
//
// An offer is a change to the system (acpsys.OpOffer; docs/dun-acp.md
// "Sharing between hosts"). On an owner in a system the Share… dialog
// asks the owner to draft it (offerDrafter: POST /shares/offers/check, the
// terms checked there, the change's subject and value back) and approves
// it with relay/Approve.tsx (a passkey or the authenticator); the owner
// takes it from the folded log. Stop sharing is the withdrawal
// (withdrawAsk). An owner in no system (an old single-host setup) records
// the offer itself, at once: applyLocal.

import { gwFetch } from "../net";
import { hostPath, tilde } from "../hosts";
import { gql, orOld, routeError, routeShape } from "../gql/client";
import { readFailed, readWorked } from "../readfail";
import { BlessProviderDocument, EditModelDocument, SetupModelDocument, StopShareDocument, UseShareDocument } from "../gql/graphql";
import type { Ask } from "../relay/log";
import type { HostMCP } from "./hostwin";

// ---- GET /shares

/** Today's use of an offer, as the owner counts it. */
export interface Usage {
  usd: number;
  calls: number;
  promptTokens?: number;
  completionTokens?: number;
  refused?: number;
}

export type ShareKind = "provider" | "mcp";

/**
 * The owner's answer on zero data retention for a provider, by its own
 * config (dund's ZDRTerms; docs/dun-acp.md "Sharing between hosts"): how
 * it honours ZDR ("openrouter", "gateway", "local"; absent, it can't), the
 * models its gateway says can't, and its person's blessings. zdr is the
 * old flag (how is set), from an owner older than zdrHow.
 */
export interface ZdrTerms {
  zdr?: boolean;
  zdrHow?: string;
  noZdrIds?: string[];
  blessed?: boolean;
  blessedIds?: string[];
}

/** What this host offers. */
export interface MadeOffer extends ZdrTerms {
  kind: ShareKind;
  name: string;
  hosts: string[];
  models?: string[];
  capUSD?: number;
  at?: string;
  approval?: string;
  subject?: string;
  /** The owner's count, by caller. */
  today?: Record<string, Usage>;
}

/** One thing another host offers this one. */
export interface ReceivedOffer extends ZdrTerms {
  kind: ShareKind;
  name: string;
  models?: string[];
  capUSD?: number;
  /** This host's use today, as the owner counts it. */
  today?: Usage;
  id: string; // "<host>:<name>"
  /** A provider: in dun's config here. */
  used?: boolean;
}

/** A paired host and what it offers this one; an offline one offers nothing it can say. */
export interface Received {
  host: string;
  online: boolean;
  path?: string; // lan, public, overlay, tunnel, hub, relay
  latencyMs?: number;
  error?: string;
  offers: ReceivedOffer[];
}

/** Where this host uses a host-provided server or provider. */
export interface ShareUse {
  id: string;
  kind: ShareKind;
  host: string;
  name: string;
  scope: "host" | "folder" | "session";
  path?: string;
  agent?: string;
  session?: string;
  mode?: "scripted" | "inline" | "";
  on: boolean;
}

export interface Shares {
  host: string;
  /** The host is in a system: an offer is approved there (offerDrafter, withdrawAsk); else it is recorded on the host (applyLocal). */
  system: boolean;
  offers: MadeOffer[];
  received: Received[];
  uses: ShareUse[];
  /** dund's part is missing (not running): the uses alone are known. */
  error?: string;
}

const arr = <T>(v: unknown, ok: (x: any) => boolean): T[] => (Array.isArray(v) ? (v.filter((x) => x && ok(x)) as T[]) : []);

export function toShares(j: any): Shares {
  return {
    host: typeof j?.host === "string" ? j.host : "",
    system: j?.system === true,
    offers: arr<MadeOffer>(j?.offers, (o) => typeof o.name === "string").map((o) => ({ ...o, hosts: Array.isArray(o.hosts) ? o.hosts : [] })),
    received: arr<Received>(j?.received, (r) => typeof r.host === "string").map((r) => ({ ...r, online: !!r.online, offers: arr<ReceivedOffer>(r.offers, (o) => typeof o.name === "string") })),
    uses: arr<ShareUse>(j?.uses, (u) => typeof u.id === "string"),
    error: typeof j?.error === "string" && j.error ? j.error : undefined,
  };
}

async function call(host: string, route: string, method: string, body?: unknown): Promise<any> {
  const init: RequestInit = { method, credentials: "same-origin" };
  if (body !== undefined) {
    init.headers = { "Content-Type": "application/json" };
    init.body = JSON.stringify(body);
  }
  const r = await gwFetch(hostPath(host, route), init);
  if (!r.ok) throw new Error((await r.text()).trim() || `${route}: ${r.status}`);
  return r.json();
}

/** host's shares; null from a dun-acp older than /shares, or one that does not answer. */
export async function fetchShares(host: string): Promise<Shares | null> {
  try {
    const r = await gwFetch(hostPath(host, "shares"), { credentials: "same-origin" });
    if (!r.ok) throw await routeError(r);
    const s = toShares(await r.json());
    readWorked(host, "shares");
    return s;
  } catch (e) {
    readFailed(host, "shares", e); // the host window's line
    return null;
  }
}

/** An offer as PUT /shares/offers takes it. No ZDR term: the owner decides from its own config. */
export interface OfferBody {
  kind: ShareKind;
  name: string;
  hosts: string[];
  models?: string[];
  capUSD?: number;
}

/** PUT /shares/use's (and DELETE's) body. */
export interface UseBody {
  kind: ShareKind;
  id: string;
  scope?: "host" | "folder" | "session";
  path?: string;
  agent?: string;
  session?: string;
  mode?: "scripted" | "inline";
}

/** PUT /shares/use: the mutation useShare where the path serves /api/, else the route. */
export const putUse = (host: string, b: UseBody): Promise<ShareUse> =>
  orOld(
    host,
    () => gql(host, UseShareDocument, { body: b }).then((d) => routeShape<ShareUse>(d.dun.v1.useShare, [])),
    () => call(host, "shares/use", "PUT", b),
  );
/** DELETE /shares/use: the mutation stopShare where the path serves /api/, else the route. */
export const stopUse = (host: string, b: UseBody): Promise<ShareUse> =>
  orOld(
    host,
    () => gql(host, StopShareDocument, { body: b }).then((d) => routeShape<ShareUse>(d.dun.v1.stopShare, [])),
    () => call(host, "shares/use", "DELETE", b),
  );

/**
 * A model another host shares, as dun's model on host: the provider is
 * added to dun's config there (PUT /shares/use), then made the default
 * with model (POST /setup-model {provider, model}: no URL, no key).
 */
export async function adoptSharedModel(host: string, id: string, model: string): Promise<void> {
  await putUse(host, { kind: "provider", id });
  await orOld(
    host,
    () => gql(host, SetupModelDocument, { body: { provider: id, model } }),
    () => call(host, "setup-model", "POST", { provider: id, model }),
  );
}

/**
 * POST /models: the models a provider lists, matching query (case
 * ignored; "" every one). By provider, a saved one's URL and key are used
 * on the host (the desk never has the key); by url, the provider being
 * set up or the new URL of an edit, with the key typed for it. why is the
 * provider's own answer when it gave none (a status, a network error).
 */
export async function searchModels(host: string, q: { provider: string } | { url: string; key?: string }, query: string): Promise<{ models: string[]; why?: string }> {
  const j = await call(host, "models", "POST", { ...q, query });
  return { models: j?.models ?? [], why: j?.why || undefined };
}

/** POST /edit-model's body: the saved provider, its model, and a new URL or key (absent: kept). A peer provider takes neither. */
export interface ModelEdit {
  provider: string;
  model: string;
  url?: string;
  key?: string;
}

/** POST /edit-model: a saved provider's model, URL or key, made dun's model on host. A refusal throws the gateway's words. The reply echoes no key. */
export async function editModel(host: string, e: ModelEdit): Promise<{ provider: string; model: string; keySet: boolean }> {
  return orOld(
    host,
    () => gql(host, EditModelDocument, { body: e }).then((d) => routeShape<{ provider: string; model: string; keySet: boolean }>(d.dun.v1.editModel, [])),
    () => call(host, "edit-model", "POST", e),
  );
}

// ---- the approval

/** A change the Share… dialog asks for: an offer made (or replaced), or withdrawn. */
export type OfferChange = { op: "offer"; host: string; offer: OfferBody } | { op: "withdraw"; host: string; kind: ShareKind; name: string };

/** An owner in no system: the offer is recorded on it and takes effect at once (dund's offers.json, "approval": "local"). */
export async function applyLocal(c: OfferChange): Promise<void> {
  if (c.op === "offer") await call(c.host, "shares/offers", "PUT", c.offer);
  else await call(c.host, `shares/offers/${encodeURIComponent(c.kind)}/${encodeURIComponent(c.name)}`, "DELETE");
}

/**
 * The system's change for an offer, drafted by its owner (POST
 * /h/<owner>/shares/offers/check: the terms checked there, a 400 says
 * why not): {op: "offer", subject: "<kind>:<owner>:<name>", value: the
 * offer's JSON, base64}. One draft per terms, so a wrong code's retry
 * approves the same change.
 */
export function offerDrafter(host: string): (offer: OfferBody) => Promise<Ask> {
  const drafts = new Map<string, Promise<Ask>>();
  return (offer) => {
    const key = JSON.stringify(offer);
    let d = drafts.get(key);
    if (!d) {
      d = call(host, "shares/offers/check", "POST", offer).then((j) => {
        if (typeof j?.subject !== "string" || typeof j?.value !== "string") throw new Error(`${host} did not draft the offer`);
        return { op: "offer", subject: j.subject, value: j.value } as Ask;
      });
      d.catch(() => drafts.delete(key));
      drafts.set(key, d);
    }
    return d;
  };
}

/** The system's change that withdraws an offer: its subject, as its owner says it ("<kind>:<owner>:<name>"). */
export function withdrawAsk(o: Pick<MadeOffer, "kind" | "name" | "subject">, owner: string): Ask {
  return { op: "withdraw", subject: o.subject || `${o.kind}:${owner}:${o.name}` };
}

// ---- words

/** "$5", "$1.21". */
export function usd(n: number): string {
  return Number.isInteger(n) ? `$${n}` : `$${n.toFixed(2)}`;
}

/** "3 ms", "<1 ms"; "" not known. */
export function msWords(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms)) return "";
  return ms < 1 ? "<1 ms" : `${Math.round(ms)} ms`;
}

/** The peer link's path in a word or two. */
export function pathWords(path: string | undefined): string {
  switch (path) {
    case "lan":
      return "peer link";
    case "public":
      return "peer link, public";
    case "overlay":
      return "overlay";
    case "tunnel":
      return "tunnel";
    case "hub":
      return "via the hub";
    case "relay":
      return "via relay";
  }
  return path ?? "";
}

/** Today's use by caller, the owner's side: "hz $1.21, mac $0.40 today", "hz 4 calls today"; "" none. */
export function usageWords(kind: ShareKind, today: Record<string, Usage> | undefined): string {
  const ws = Object.entries(today ?? {})
    .filter(([, u]) => u && (u.calls > 0 || u.usd > 0 || (u.refused ?? 0) > 0))
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([h, u]) => {
      const n = kind === "provider" && (u.usd > 0 || !u.calls) ? `${h} $${u.usd.toFixed(2)}` : `${h} ${u.calls} call${u.calls === 1 ? "" : "s"}`;
      return u.refused ? `${n} (${u.refused} refused)` : n;
    });
  return ws.length ? `${ws.join(", ")} today` : "";
}

/** The owner's row: "shared with hz, mac · hz $1.21 today", or "this host only". */
export function ownerMeta(o: MadeOffer | undefined): string {
  if (!o || o.hosts.length === 0) return "this host only";
  return [`shared with ${o.hosts.join(", ")}`, usageWords(o.kind, o.today)].filter(Boolean).join(" · ");
}

/**
 * The owner's ZDR answer in words: "ZDR: OpenRouter", "ZDR: gateway"
 * (", 2 models without"), "ZDR: local", or, when it can't, "no ZDR" or
 * "no ZDR · blessed" (its person blessed it: its calls run without ZDR,
 * unasked; a few models blessed: "no ZDR · blessed: m1, m2").
 */
export function zdrWords(z: ZdrTerms | undefined): string {
  const without = z?.noZdrIds?.length ? `, ${z.noZdrIds.length} model${z.noZdrIds.length === 1 ? "" : "s"} without` : "";
  switch (z?.zdrHow) {
    case "openrouter":
      return "ZDR: OpenRouter";
    case "gateway":
      return "ZDR: gateway" + without;
    case "local":
      return "ZDR: local";
    case "shared":
      return "ZDR: its owner decides";
  }
  if (!z?.zdrHow && z?.zdr) return "ZDR"; // an older owner: its word, not how
  if (z?.blessed) return "no ZDR · blessed";
  if (z?.blessedIds?.length) return `no ZDR · blessed: ${z.blessedIds.join(", ")}`;
  return "no ZDR";
}

/** The Share… dialog's Data row: the owner's answer, decided from its own config; no vouch. */
export function dataWords(owner: string, z: ZdrTerms | undefined): string {
  const head = `Every call asks for zero data retention; ${owner} decides it by its own config`;
  if (!z) return head + ".";
  const w = zdrWords(z);
  if (z.zdrHow || z.zdr) return `${head}: ${w}.`;
  if (w.startsWith("no ZDR · blessed")) return `${head}: ${w}. Its blessed models run without ZDR, unasked.`;
  return `${head}: ${w}. A call is asked about first on the host making it ("Use it without ZDR").`;
}

/** A host's own provider's terms, from /host's row. */
export const hostTerms = (p: HostProvider): ZdrTerms => ({ zdrHow: p.zdr === "none" ? undefined : p.zdr, blessed: p.blessed, blessedIds: p.blessedModels });

/** The provider can't honour ZDR (or only some of its models can): a blessing means something there. */
export const blessable = (p: HostProvider): boolean => p.zdr === "none" || p.zdr === "gateway" || p.zdr === "shared";

/** A use's scope: "every session", "~/src/horizon", the session's name. */
export function scopeWords(u: Pick<ShareUse, "scope" | "path" | "session">, home?: string, sessionName?: string): string {
  if (u.scope === "folder") return tilde(u.path ?? "", home);
  if (u.scope === "session") return sessionName || "one session";
  return "every session";
}

/** The owner being offline, said on each of its rows; nothing switches by itself. */
export const offlineWords = (owner: string) => `${owner} is offline`;

/** The user's MCP row: "every session · scripted · 6 ms"; "desktop is offline". */
export function useMeta(u: Pick<ShareUse, "scope" | "path" | "session" | "mode" | "host">, rec: Received | undefined, home?: string, sessionName?: string): string {
  if (rec && !rec.online) return offlineWords(u.host);
  return [scopeWords(u, home, sessionName), u.mode || "scripted", msWords(rec?.latencyMs)].filter(Boolean).join(" · ");
}

/** The user's provider row: "peer link · 3 ms · cap $5/day"; "desktop is offline". */
export function providerUseMeta(owner: string, rec: Received | undefined, o: ReceivedOffer | undefined): string {
  if (!rec) return "";
  if (!rec.online) return offlineWords(owner);
  if (!o) return `no longer offered by ${owner}`;
  return [pathWords(rec.path), msWords(rec.latencyMs), o.capUSD ? `cap ${usd(o.capUSD)}/day` : "", o.today && o.today.usd > 0 ? `${usd(Number(o.today.usd.toFixed(2)))} today` : ""].filter(Boolean).join(" · ");
}

// ---- a host window's rows

/** One of dun's providers on a host, as /host lists it (no URL, no key). */
export interface HostProvider {
  name: string;
  kind?: "peer" | string;
  at?: string;
  local?: boolean;
  key?: boolean;
  active?: boolean;
  /** How it honours ZDR by dun's rules on the host: "openrouter", "gateway", "local", "shared", or "none"; absent, an older /host that does not say. */
  zdr?: string;
  /** The person blessed the whole provider; blessedModels, models one by one (POST /providers/bless). */
  blessed?: boolean;
  blessedModels?: string[];
}

/** POST /providers/bless: the person's blessing of a provider (model "" the whole of it), or unblessing (the whole provider: every blessing of it). */
export async function bless(host: string, provider: string, blessed: boolean, model = ""): Promise<HostProvider> {
  const j = await blessCall(host, { provider, model, blessed });
  return j?.provider as HostProvider;
}

/** POST /providers/bless: the mutation blessProvider where the path serves /api/, else the route. */
function blessCall(host: string, b: { provider?: string; model?: string; agent?: string; blessed: boolean }): Promise<any> {
  return orOld(
    host,
    () => gql(host, BlessProviderDocument, { body: b }).then((d) => routeShape<any>(d.dun.v1.blessProvider, [])),
    () => call(host, "providers/bless", "POST", b),
  );
}

/** POST /providers/bless {agent}: the person's blessing of an agent other than dun (its starts go unasked, "no ZDR · blessed"), or unblessing it (agents/zdr.ts). */
export async function blessAgent(host: string, agent: string, blessed: boolean): Promise<{ name: string; noZdr: string; blessed: boolean }> {
  const j = await blessCall(host, { agent, blessed });
  return j?.agent;
}

/** A row of Providers, MCP servers or Offered to <host>. */
export interface ShareRow {
  key: string;
  kind: ShareKind;
  name: string;
  /** The faint words after the name. */
  what: string;
  /** The right side. */
  meta: string;
  /** The owner is offline: the row is faint. */
  faint?: boolean;
  /** The owner's row: Share… opens the dialog for it. */
  share?: boolean;
  /** Offered to this host, not used yet: Use on <host>… */
  offered?: ReceivedOffer & { owner: string };
  /** The host's own MCP server (its /host row), for the state words. */
  mcp?: HostMCP;
  /** A provider a blessing means something on: Bless (blessed false) or Unbless. */
  bless?: { provider: string; blessed: boolean };
  /** A saved provider of dun's on the host (/host lists it): Edit… its model; its URL and key too unless it is another host's (peer). key: one is saved. shared: the hosts this host shares it with (they use its URL and key). */
  edit?: { provider: string; peer: boolean; key: boolean; active: boolean; shared?: string[] };
}

const splitID = (id: string): [string, string] => {
  const i = id.indexOf(":");
  return i > 0 ? [id.slice(0, i), id.slice(i + 1)] : ["", id];
};

const recOf = (sh: Shares | null, host: string) => sh?.received.find((r) => r.host === host);

/**
 * The Providers section: the host's own (each "shared with …" or "this
 * host only", Share… on it), then those another host shares with it
 * ("from desktop · its key stays there", the path, latency and cap; faint
 * when the owner is offline). providers undefined: an older /host, so
 * only what /shares says.
 */
export function providerRows(providers: HostProvider[] | undefined, sh: Shares | null): ShareRow[] {
  const known = !!sh && !sh.error;
  const list: HostProvider[] = providers ?? [
    ...(sh?.offers.filter((o) => o.kind === "provider").map((o) => ({ name: o.name })) ?? []),
    ...(sh?.uses.filter((u) => u.kind === "provider" && u.on).map((u) => ({ name: u.id, kind: "peer" })) ?? []),
  ];
  const own: ShareRow[] = [];
  const peer: ShareRow[] = [];
  for (const p of list) {
    if (p.kind === "peer") {
      const [owner, name] = splitID(p.name);
      const rec = recOf(sh, owner);
      const o = rec?.offers.find((x) => x.kind === "provider" && x.name === name);
      const mine = p.blessed ? "blessed here" : "";
      peer.push({
        key: "p:" + p.name,
        kind: "provider",
        name,
        what: [`from ${owner}`, "its key stays there", o ? zdrWords(o) : "", mine].filter(Boolean).join(" · "),
        meta: providerUseMeta(owner, rec, o),
        faint: !!rec && (!rec.online || !o),
        bless: { provider: p.name, blessed: !!p.blessed },
        edit: providers ? { provider: p.name, peer: true, key: false, active: !!p.active } : undefined,
      });
      continue;
    }
    const offer = sh?.offers.find((o) => o.kind === "provider" && o.name === p.name);
    // Its ZDR answer: a no-ZDR one always (the signal), a ZDR one when
    // shared (the offer's answer); a blessing on a gateway's models too.
    const t = p.zdr ? hostTerms(p) : undefined;
    let zw = "";
    if (t && !t.zdrHow) zw = zdrWords(t);
    else if (offer?.hosts.length) zw = zdrWords(t ?? offer);
    else if (t?.blessedIds?.length) zw = `blessed: ${t.blessedIds.join(", ")}`;
    own.push({
      key: "p:" + p.name,
      kind: "provider",
      name: p.name,
      what: [p.local ? "on this machine" : p.at, p.key ? "key here" : "", zw].filter(Boolean).join(" · "),
      meta: known ? ownerMeta(offer) : "",
      share: known,
      bless: providers && blessable(p) ? { provider: p.name, blessed: !!p.blessed || !!p.blessedModels?.length } : undefined,
      edit: providers ? { provider: p.name, peer: false, key: !!p.key, active: !!p.active, shared: offer?.hosts.length ? offer.hosts : undefined } : undefined,
    });
  }
  return [...own, ...peer];
}

/**
 * The MCP servers section: the host's every-session servers from /host
 * (its own "shared with hz" or "this host only"; another host's "from
 * desktop", with scope, mode and latency), then the uses of another
 * host's server in one folder or one session (from /shares), then what
 * the host offers from dun's own config that /host did not list.
 */
export function mcpRows(mcp: HostMCP[], sh: Shares | null, home?: string, sessionName?: (agent: string, id: string) => string | undefined): ShareRow[] {
  const known = !!sh && !sh.error;
  const out: ShareRow[] = [];
  const listed = new Set<string>();
  for (const m of mcp) {
    listed.add(m.id);
    if (m.transport === "host") {
      const [owner, name] = m.from ? [m.from, splitID(m.id)[1]] : splitID(m.id);
      const rec = recOf(sh, owner);
      const u = sh?.uses.find((x) => x.id === m.id && x.scope === "host");
      const mode = u?.mode || (m.via === "inline" ? "inline" : "scripted");
      out.push({
        key: "m:" + m.id,
        kind: "mcp",
        name,
        what: `from ${owner}`,
        meta: m.on ? useMeta({ scope: "host", mode, host: owner }, rec, home) : "off",
        faint: !!rec && !rec.online,
        mcp: m,
      });
      continue;
    }
    const offer = sh?.offers.find((o) => o.kind === "mcp" && o.name === m.id);
    out.push({ key: "m:" + m.id, kind: "mcp", name: m.id, what: "", meta: known ? ownerMeta(offer) : "", share: known, mcp: m });
  }
  for (const u of sh?.uses ?? []) {
    if (u.kind !== "mcp" || !u.on || (u.scope === "host" && listed.has(u.id))) continue;
    const rec = recOf(sh, u.host);
    out.push({
      key: `u:${u.id}:${u.scope}:${u.path ?? ""}:${u.agent ?? ""}:${u.session ?? ""}`,
      kind: "mcp",
      name: u.name,
      what: `from ${u.host}`,
      meta: useMeta(u, rec, home, u.agent && u.session ? sessionName?.(u.agent, u.session) : undefined),
      faint: !!rec && !rec.online,
    });
  }
  for (const o of sh?.offers ?? []) {
    if (o.kind !== "mcp" || listed.has(o.name)) continue;
    out.push({ key: "m:" + o.name, kind: "mcp", name: o.name, what: "dun's config", meta: ownerMeta(o), share: known });
  }
  return out;
}

/** "Offered to <host>": what an online host offers this one that it does not use yet, with Use on <host>…. */
export function offeredRows(sh: Shares | null): ShareRow[] {
  const out: ShareRow[] = [];
  for (const rec of sh?.received ?? []) {
    if (!rec.online) continue;
    for (const o of rec.offers) {
      const used = o.kind === "provider" ? !!o.used : !!sh?.uses.some((u) => u.id === o.id && u.on);
      if (used) continue;
      const terms =
        o.kind === "provider"
          ? [o.models?.length ? `${o.models.length} model${o.models.length === 1 ? "" : "s"}` : "all models", o.capUSD ? `cap ${usd(o.capUSD)}/day` : "", zdrWords(o)]
          : [];
      out.push({
        key: `o:${o.id}`,
        kind: o.kind,
        name: o.name,
        what: [`from ${rec.host}`, "not used yet", ...terms].filter(Boolean).join(" · "),
        meta: msWords(rec.latencyMs),
        offered: { ...o, owner: rec.host },
      });
    }
  }
  return out;
}

/** The New host model step's choices: providers an online host shares with this one. */
export function sharedModels(sh: Shares | null): (ReceivedOffer & { owner: string; latencyMs?: number })[] {
  const out: (ReceivedOffer & { owner: string; latencyMs?: number })[] = [];
  for (const rec of sh?.received ?? []) {
    if (!rec.online) continue;
    for (const o of rec.offers) if (o.kind === "provider") out.push({ ...o, owner: rec.host, latencyMs: rec.latencyMs });
  }
  return out;
}

// ---- the dialogs' forms

export interface ShareForm {
  kind: ShareKind;
  name: string;
  hosts: string[];
  allModels: boolean;
  /** The models picked, by id, comma- or space-separated. */
  models: string;
  /** The daily cap per host, in USD, as typed. Required for a provider. */
  cap: string;
}

/** The form as an offer, or why not. The cap is not optional: a provider is never shared without one. */
export function offerFromForm(f: ShareForm): { offer: OfferBody } | { error: string } {
  const hosts = [...new Set(f.hosts)].sort();
  if (hosts.length === 0) return { error: "Pick the hosts to share it with." };
  if (f.kind === "mcp") return { offer: { kind: "mcp", name: f.name, hosts } };
  const cap = Number(f.cap.trim().replace(/^\$/, ""));
  if (!f.cap.trim() || !Number.isFinite(cap) || cap <= 0) return { error: "A daily cap is required: the most each host may spend a day." };
  const offer: OfferBody = { kind: "provider", name: f.name, hosts, capUSD: cap };
  if (!f.allModels) {
    const models = [...new Set(f.models.split(/[\s,]+/).filter(Boolean))];
    if (models.length === 0) return { error: "Name the models to share, or share all." };
    offer.models = models;
  }
  return { offer };
}

/** The form an existing offer opens with (or a new one's: no hosts, all models, a $5 cap filled in). */
export function shareFormOf(kind: ShareKind, name: string, o: MadeOffer | undefined): ShareForm {
  return {
    kind,
    name,
    hosts: o?.hosts ?? [],
    allModels: !o?.models?.length,
    models: (o?.models ?? []).join(", "),
    cap: o?.capUSD ? String(o.capUSD) : "5",
  };
}

export type UseScope = "host" | "folder" | "session";

export interface UseForm {
  kind: ShareKind;
  id: string;
  scope: UseScope;
  /** The folder, absolute or under ~. */
  path: string;
  /** The session, "<agent>/<id>". */
  session: string;
  mode: "scripted" | "inline";
}

/** The form as PUT /shares/use's body, or why not. A provider is host-wide: no scope, no mode. */
export function useFromForm(f: UseForm, home?: string): { use: UseBody } | { error: string } {
  if (f.kind === "provider") return { use: { kind: "provider", id: f.id } };
  if (f.scope === "folder") {
    let p = f.path.trim();
    if (p === "~" || p.startsWith("~/")) {
      if (!home) return { error: "The folder's full path, from /." };
      p = home.replace(/\/+$/, "") + p.slice(1);
    }
    if (!p.startsWith("/")) return { error: "The folder's full path, from /." };
    return { use: { kind: "mcp", id: f.id, scope: "folder", path: p.replace(/\/+$/, "") || "/", mode: f.mode } };
  }
  if (f.scope === "session") {
    const i = f.session.indexOf("/");
    if (i <= 0 || i === f.session.length - 1) return { error: "Pick the session." };
    return { use: { kind: "mcp", id: f.id, scope: "session", agent: f.session.slice(0, i), session: f.session.slice(i + 1), mode: f.mode } };
  }
  return { use: { kind: "mcp", id: f.id, scope: "host", mode: f.mode } };
}

// ---- the Map

export interface MapNode {
  host: string;
  /** What it offers, by name. */
  offers: string[];
  /** What it uses from others, by name. */
  uses: string[];
  /** Its /shares answered. */
  seen: boolean;
}

export interface MapEdge {
  from: string; // the owner
  to: string; // the user
  used: string[];
  /** Offered, not used. */
  offered: string[];
  path?: string;
  offline?: boolean;
}

export interface ShareMap {
  nodes: MapNode[];
  edges: MapEdge[];
}

const add = (xs: string[], x: string) => {
  if (!xs.includes(x)) xs.push(x);
};

/**
 * Who uses what, and by which path: an edge from each owner to each host
 * it offers something, its used names (the user's uses, else the owner's
 * count of the user's calls today) and the rest offered; the path is the
 * user's view of the link. hosts is every host the desk knows.
 */
export function mapData(states: Shares[], hosts: string[]): ShareMap {
  const byHost = new Map(states.map((s) => [s.host, s]));
  const names: string[] = [];
  for (const h of [...hosts, ...states.map((s) => s.host), ...states.flatMap((s) => s.received.map((r) => r.host))]) if (h) add(names, h);
  const edges = new Map<string, MapEdge>();
  const edge = (from: string, to: string) => {
    const k = from + "\u0000" + to;
    let e = edges.get(k);
    if (!e) edges.set(k, (e = { from, to, used: [], offered: [] }));
    return e;
  };
  // The user's view: what it uses, and how it reaches the owner.
  for (const s of states) {
    for (const r of s.received) {
      const used = s.uses.filter((u) => u.host === r.host && u.on).map((u) => u.name);
      for (const o of r.offers) if (o.kind === "provider" && o.used) used.push(o.name);
      const offered = r.offers.map((o) => o.name).filter((n) => !used.includes(n));
      if (!used.length && !offered.length) continue;
      const e = edge(r.host, s.host);
      for (const n of used) add(e.used, n);
      for (const n of offered) add(e.offered, n);
      e.path = r.path;
      e.offline = !r.online;
    }
  }
  // The owner's view, for a user whose /shares did not answer.
  for (const s of states) {
    for (const o of s.offers) {
      for (const h of o.hosts) {
        if (byHost.has(h)) continue;
        const e = edge(s.host, h);
        e.path ??= s.received.find((r) => r.host === h)?.path;
        if ((o.today?.[h]?.calls ?? 0) > 0) add(e.used, o.name);
        else if (!e.used.includes(o.name)) add(e.offered, o.name);
      }
    }
  }
  const nodes = names.map((h): MapNode => {
    const s = byHost.get(h);
    const uses: string[] = [];
    for (const e of edges.values()) if (e.to === h) for (const n of e.used) add(uses, n);
    return { host: h, offers: s ? s.offers.filter((o) => o.hosts.length).map((o) => o.name) : [], uses, seen: !!s };
  });
  return { nodes, edges: [...edges.values()] };
}

/** An edge's label: "corrallm, github · peer link"; "linear offered". */
export function edgeLabel(e: MapEdge): string {
  if (e.used.length) return [e.used.join(", "), e.offline ? "offline" : pathWords(e.path)].filter(Boolean).join(" · ");
  return `${e.offered.join(", ")} offered`;
}

/** A node's second line: "corrallm · github"; "uses corrallm, github"; both, or nothing shared. */
export function nodeLine(n: MapNode): string {
  const parts = [n.offers.join(" · "), n.uses.length ? `uses ${n.uses.join(", ")}` : ""].filter(Boolean);
  if (parts.length) return parts.join(" · ");
  return n.seen ? "nothing shared" : "not known";
}

/** Where each node sits: owners on the left, users on the right, the rest below; within each, in order. */
export function mapLayout(m: ShareMap, w: number, h: number): Map<string, { x: number; y: number }> {
  const owners = m.nodes.filter((n) => n.offers.length);
  const users = m.nodes.filter((n) => !n.offers.length && m.edges.some((e) => e.to === n.host));
  const rest = m.nodes.filter((n) => !owners.includes(n) && !users.includes(n));
  const at = new Map<string, { x: number; y: number }>();
  const column = (ns: MapNode[], x: number, top: number, bottom: number) => ns.forEach((n, i) => at.set(n.host, { x, y: top + ((bottom - top) * (i + 0.5)) / ns.length }));
  const restRow = rest.length ? 70 : 0;
  column(owners, w * 0.18, 0, h - restRow);
  column(users, w * 0.82, 0, h - restRow);
  rest.forEach((n, i) => at.set(n.host, { x: (w * (i + 0.5)) / rest.length, y: h - restRow / 2 }));
  return at;
}
