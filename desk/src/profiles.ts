// A session's isolation profile (docs/dun-acp.md "Isolation profiles"):
// one of agentkit's (open, loose, balanced, secure, paranoid, weakest
// first), or none. A host says the profiles, the system's and its own
// minimum (the stricter applies) and the sessions running looser than it
// (GET /h/<host>/host/profiles). A start below the minimum, or a running
// session widened, goes only with the person's confirmation: a system
// change (op set, the host's loosen subject) approved with the passkey or
// the code (relay/Approve.tsx), whose request the session/new or
// set_config_option then names. Pure but the call.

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

export interface ProfileRow {
  agent: string;
  session: string;
  title?: string;
  profile: string;
  below: boolean;
  /** An agent other than dun: it carries no profile. */
  external?: boolean;
  by?: string;
  method?: string;
  at?: string;
}

export interface Profiles {
  profiles: Stamp[];
  minimum: { system: Stamp; host: Stamp; error?: string };
  effective: Stamp;
  subjects: { system: string; host: string; loosen: string };
  /** The host is in a system: a loosening can be confirmed. */
  system: boolean;
  sessions: ProfileRow[];
}

/** The names, weakest first; "none" (no profile) below them all. */
export const NAMES = ["open", "loose", "balanced", "secure", "paranoid"];
export const NONE = "none";

const stamp = (j: any): Stamp => ({ name: typeof j?.name === "string" ? j.name : "", revision: typeof j?.revision === "string" ? j.revision : "", hash: typeof j?.hash === "string" ? j.hash : "" });

export function toProfiles(j: any): Profiles {
  const arr = (x: any) => (Array.isArray(x) ? x : []);
  return {
    profiles: arr(j?.profiles).map(stamp).filter((s: Stamp) => s.name),
    minimum: { system: stamp(j?.minimum?.system), host: stamp(j?.minimum?.host), error: typeof j?.minimum?.error === "string" && j.minimum.error ? j.minimum.error : undefined },
    effective: stamp(j?.effective),
    subjects: { system: j?.subjects?.system ?? "", host: j?.subjects?.host ?? "", loosen: j?.subjects?.loosen ?? "" },
    system: !!j?.system,
    sessions: arr(j?.sessions).filter((r: any) => r && typeof r.session === "string"),
  };
}

/** GET /host/profiles; null from a dun-acp before profiles. */
export async function profilesOf(host: string): Promise<Profiles | null> {
  const r = await gwFetch(hostPath(host, "host/profiles"), { credentials: "same-origin" });
  if (r.status === 404) return null;
  if (!r.ok) throw new Error((await r.text()).trim() || `host/profiles: ${r.status}`);
  return toProfiles(await r.json());
}

/** A name's place on the ladder: none -1. */
export function rank(name: string): number {
  return NAMES.indexOf(name.split("@")[0]);
}

/** A stamp's name, "none" for none. */
export const nameOf = (s: Stamp | undefined) => (s && s.name ? s.name : NONE);

/** Moving from one profile to another loosens it: asked of the person. */
export function loosens(from: string, to: string): boolean {
  return rank(to) < rank(from);
}

/** Whether starting at name needs the person's confirmation on this host. */
export function needsConfirm(p: Profiles | null, name: string): boolean {
  if (!p) return false;
  return !!p.minimum.error || loosens(nameOf(p.effective), name);
}

/** A ref with the revision of this host's profiles ("secure@v0.51"), "" for none. */
export function refOf(p: Profiles, name: string): { ref: string; hash: string } {
  const s = p.profiles.find((x) => x.name === name);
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
  profile: string;
  hash: string;
  from?: string;
  minimum?: string;
  summary: string;
}

/** The system change that confirms a loosening (op set of the host's loosen subject). */
export function loosenAsk(p: Profiles, l: Loosening): Ask {
  const v: any = { request: l.request, agent: l.agent, profile: l.profile, hash: l.hash, summary: l.summary };
  if (l.session) v.session = l.session;
  if (l.from) v.from = l.from;
  if (l.minimum) v.minimum = l.minimum;
  return { op: "set", subject: p.subjects.loosen, value: b64(utf8(JSON.stringify(v))) };
}

/** The system change that sets a minimum (the system's or the host's subject); none clears it. */
export function minimumAsk(p: Profiles, which: "system" | "host", name: string): Ask {
  const s = p.profiles.find((x) => x.name === name);
  const subject = which === "system" ? p.subjects.system : p.subjects.host;
  return { op: "set", subject, value: s ? b64(utf8(JSON.stringify(s))) : "" };
}

/** The words of a loosening, for the person approving it. */
export function loosenWords(name: string, min: string, from?: string): string {
  if (from) return `Widen this session from ${from} to ${name}. Its commands and sub-agents get what ${name} allows.`;
  return `Start this session at ${name}, below this host's minimum (${min}). It goes to History.`;
}

/** The words of starting an agent other than dun under a minimum (it carries no profile), and of its start without zero data retention too when zdrWarn is given: one approval answers both. */
export function externalWords(agent: string, min: string, zdrWarn?: string): string {
  const head = `Start ${agent} with no isolation profile, below this host's minimum (${min}): an agent other than dun carries none.`;
  return zdrWarn ? `${head} ${zdrWarn}. Your approval answers both, for this start. It goes to History.` : `${head} It goes to History.`;
}

/** The session's profile option (dun's, category _profile). */
export function profileOption(config: ConfigOption[]): ConfigOption | undefined {
  return config.find((o) => o.id === "profile" && o.type === "select");
}

/** The session's profile name from its option, undefined when its agent says none. */
export function sessionProfile(config: ConfigOption[]): string | undefined {
  const o = profileOption(config);
  return o && o.type === "select" ? o.current || NONE : undefined;
}
