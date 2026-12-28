// A session's sandbox (docs/dun-acp.md "Sandboxes"):
// one of agentkit's (open, loose, balanced, secure, paranoid, weakest
// first), or none: agentkit calls them isolation profiles, dun sandboxes
// ("profile" is the work-style profile, profile.ts). A host says the
// sandboxes, the system's and its own minimum (the stricter applies), the
// system's and its own default (the host's, else the system's, else the
// minimum; the minimum when the default is below it: start) and the
// sessions running looser than the minimum (GET /h/<host>/host/sandboxes). A
// start below the minimum, or a running session widened, goes only with
// the person's confirmation: a system change (op set, the host's loosen
// subject) approved with the passkey or the code (relay/Approve.tsx), whose
// request the session/new or set_config_option then names. A host from
// before 2026-12-17 answers /host/profiles only and reads the old keys
// (profile, profileApproval): old says so, and startMeta and loosenAsk
// write them. Pure but the call.

import { gwFetch } from "./net";
import { hostPath } from "./hosts";
import { b64, utf8 } from "./relay/bytes";
import type { Ask } from "./relay/log";
import type { ConfigOption } from "./session";

export interface Stamp {
  name: string;
  revision: string;
  hash: string;
}

export interface SandboxRow {
  agent: string;
  session: string;
  title?: string;
  sandbox: string;
  below: boolean;
  /** An agent other than dun: it carries no sandbox. */
  external?: boolean;
  by?: string;
  method?: string;
  at?: string;
}

export interface Sandboxes {
  sandboxes: Stamp[];
  minimum: { system: Stamp; host: Stamp; error?: string };
  effective: Stamp;
  /** The system's and the host's default; error: one could not be read (it is skipped). */
  default: { system: Stamp; host: Stamp; error?: string };
  /** What a new session that names no sandbox starts at: the default, else the minimum. A host from before defaults: effective. */
  start: Stamp;
  /** The system settings; systemDefault and hostDefault "" on a host from before defaults. */
  subjects: { system: string; host: string; loosen: string; systemDefault: string; hostDefault: string };
  /** The host is in a system: a loosening can be confirmed. */
  system: boolean;
  sessions: SandboxRow[];
  /** A host from before 2026-12-17: it reads _meta.dun.profile and profileApproval. */
  old?: boolean;
}

/** The names, weakest first; "none" (no sandbox) below them all. */
export const NAMES = ["open", "loose", "balanced", "secure", "paranoid"];
export const NONE = "none";

const stamp = (j: any): Stamp => ({ name: typeof j?.name === "string" ? j.name : "", revision: typeof j?.revision === "string" ? j.revision : "", hash: typeof j?.hash === "string" ? j.hash : "" });

export function toSandboxes(j: any): Sandboxes {
  const arr = (x: any) => (Array.isArray(x) ? x : []);
  const old = !Array.isArray(j?.sandboxes) && Array.isArray(j?.profiles);
  return {
    sandboxes: arr(old ? j?.profiles : j?.sandboxes).map(stamp).filter((s: Stamp) => s.name),
    minimum: { system: stamp(j?.minimum?.system), host: stamp(j?.minimum?.host), error: typeof j?.minimum?.error === "string" && j.minimum.error ? j.minimum.error : undefined },
    effective: stamp(j?.effective),
    default: { system: stamp(j?.default?.system), host: stamp(j?.default?.host), error: typeof j?.default?.error === "string" && j.default.error ? j.default.error : undefined },
    start: stamp(j?.start?.name ? j.start : j?.effective),
    subjects: {
      system: j?.subjects?.system ?? "",
      host: j?.subjects?.host ?? "",
      loosen: j?.subjects?.loosen ?? "",
      systemDefault: j?.subjects?.systemDefault ?? "",
      hostDefault: j?.subjects?.hostDefault ?? "",
    },
    system: !!j?.system,
    sessions: arr(j?.sessions)
      .filter((r: any) => r && typeof r.session === "string")
      .map((r: any) => ({ ...r, sandbox: typeof r.sandbox === "string" ? r.sandbox : (r.profile ?? "") })),
    ...(old ? { old } : {}),
  };
}

/** GET /host/sandboxes (/host/profiles on a host from before 2026-12-17); null from a dun-acp before sandboxes. */
export async function sandboxesOf(host: string): Promise<Sandboxes | null> {
  let r = await gwFetch(hostPath(host, "host/sandboxes"), { credentials: "same-origin" });
  if (r.status === 404) r = await gwFetch(hostPath(host, "host/profiles"), { credentials: "same-origin" });
  if (r.status === 404) return null;
  if (!r.ok) throw new Error((await r.text()).trim() || `host/sandboxes: ${r.status}`);
  return toSandboxes(await r.json());
}

/** What a session/new carries in _meta.dun for its sandbox: name (undefined: the host's default, else its minimum) and the person's confirmation, in the keys p's host reads. */
export function startMeta(p: Sandboxes | null, name?: string, approval?: string): { sandbox?: string; sandboxApproval?: string; profile?: string; profileApproval?: string } {
  const [k, ka] = p?.old ? (["profile", "profileApproval"] as const) : (["sandbox", "sandboxApproval"] as const);
  return { ...(name !== undefined ? { [k]: name } : {}), ...(approval ? { [ka]: approval } : {}) };
}

/** The _meta.dun key of a set_config_option's confirmation for option id ("profile": a dun from before 2026-12-17). */
export const approvalKey = (id: string) => (id === "profile" ? "profileApproval" : "sandboxApproval");

/** A name's place on the ladder: none -1. */
export function rank(name: string): number {
  return NAMES.indexOf(name.split("@")[0]);
}

/** A stamp's name, "none" for none. */
export const nameOf = (s: Stamp | undefined) => (s && s.name ? s.name : NONE);

/** Moving from one sandbox to another loosens it: asked of the person. */
export function loosens(from: string, to: string): boolean {
  return rank(to) < rank(from);
}

/** Whether starting at name needs the person's confirmation on this host. */
export function needsConfirm(p: Sandboxes | null, name: string): boolean {
  if (!p) return false;
  return !!p.minimum.error || loosens(nameOf(p.effective), name);
}

/** A ref with the revision of this host's sandboxes ("secure@v0.51"), "" for none. */
export function refOf(p: Sandboxes, name: string): { ref: string; hash: string } {
  const s = p.sandboxes.find((x) => x.name === name);
  return s ? { ref: `${s.name}@${s.revision}`, hash: s.hash } : { ref: "", hash: "" };
}

/** A fresh request id for one confirmation. */
export function newRequest(): string {
  const b = new Uint8Array(12);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

export interface Loosening {
  request: string;
  agent: string;
  session?: string;
  sandbox: string;
  hash: string;
  from?: string;
  minimum?: string;
  summary: string;
}

/** The system change that confirms a loosening (op set of the host's loosen subject; its sandbox as "profile" for a host from before 2026-12-17). */
export function loosenAsk(p: Sandboxes, l: Loosening): Ask {
  const v: any = { request: l.request, agent: l.agent, [p.old ? "profile" : "sandbox"]: l.sandbox, hash: l.hash, summary: l.summary };
  if (l.session) v.session = l.session;
  if (l.from) v.from = l.from;
  if (l.minimum) v.minimum = l.minimum;
  return { op: "set", subject: p.subjects.loosen, value: b64(utf8(JSON.stringify(v))) };
}

/** The system change that sets a minimum (the system's or the host's subject); none clears it. */
export function minimumAsk(p: Sandboxes, which: "system" | "host", name: string): Ask {
  return stampAsk(p, which === "system" ? p.subjects.system : p.subjects.host, name);
}

/** The system change that sets a default (the system's or the host's subject); none clears it. */
export function defaultAsk(p: Sandboxes, which: "system" | "host", name: string): Ask {
  return stampAsk(p, which === "system" ? p.subjects.systemDefault : p.subjects.hostDefault, name);
}

/** op set of subject to name's stamp, "" for none. */
function stampAsk(p: Sandboxes, subject: string, name: string): Ask {
  const s = p.sandboxes.find((x) => x.name === name);
  return { op: "set", subject, value: s ? b64(utf8(JSON.stringify(s))) : "" };
}

/** The default that applies (the host's, else the system's), "" when neither is set. */
export const defaultName = (p: Sandboxes) => p.default.host.name || p.default.system.name;

/** The default row's words when the default is below the minimum (new sessions start at the minimum then), "" otherwise. */
export function belowMinimumWords(p: Sandboxes): string {
  const d = defaultName(p);
  if (!d || d === nameOf(p.start)) return "";
  return `Below this host's minimum (${nameOf(p.effective)}): new sessions start at ${nameOf(p.start)}.`;
}

/** The words of a loosening, for the person approving it. */
export function loosenWords(name: string, min: string, from?: string): string {
  if (from) return `Widen this session from ${from} to ${name}. Its commands and sub-agents get what ${name} allows.`;
  return `Start this session at ${name}, below this host's minimum (${min}). It goes to History.`;
}

/** The words of starting an agent other than dun under a minimum (it carries no sandbox), and of its start without zero data retention too when zdrWarn is given: one approval answers both. */
export function externalWords(agent: string, min: string, zdrWarn?: string): string {
  const head = `Start ${agent} with no sandbox, below this host's minimum (${min}): an agent other than dun carries none.`;
  return zdrWarn ? `${head} ${zdrWarn}. Your approval answers both, for this start. It goes to History.` : `${head} It goes to History.`;
}

/** The session's sandbox option (dun's, category _sandbox; "profile", _profile from a dun before 2026-12-17). */
export function sandboxOption(config: ConfigOption[]): ConfigOption | undefined {
  return config.find((o) => (o.id === "sandbox" || (o.id === "profile" && o.category === "_profile")) && o.type === "select");
}

/** The session's sandbox name from its option, undefined when its agent says none. */
export function sessionSandbox(config: ConfigOption[]): string | undefined {
  const o = sandboxOption(config);
  return o && o.type === "select" ? o.current || NONE : undefined;
}
