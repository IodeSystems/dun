// An agent other than dun (Claude Code, Codex, any other ACP agent a host
// runs) as the data policy sees it (Carl 2026-12-16; docs/dun-acp.md "The
// data policy"): whether it keeps data is the person's account with it,
// which nothing can tell, so starting one is a model pick without zero data
// retention. It is marked "no ZDR" as such a model is, and asked about
// first: Deny, Allow for this session, Allow once. "Allow for this session"
// lasts this desk's session (until the page is loaded again): its later
// starts on that host go unasked. A blessed agent ("no ZDR · blessed")
// starts unasked. The gateway refuses a start that carries no yes
// (_meta.dun.withoutZdr). Pure but the session's memory.

import { agentTitle, type AgentInfo } from "../hosts";

/** An agent's no-ZDR mark and the question asked before it starts, or null (dun; a gateway before it). */
export function agentNoZdr(a: AgentInfo | undefined): { mark: string; warn: string; blessed: boolean } | null {
  if (!a || typeof a.noZdr !== "string" || !a.noZdr) return null;
  return { mark: a.noZdr, warn: a.warn || `${agentTitle(a)} can't honour zero data retention`, blessed: a.blessed === true };
}

const allowed = new Set<string>();
const key = (host: string, agent: string) => host + "\u0000" + agent;

/** The person's Allow for this session: the agent's later starts on host go unasked until the page loads again. */
export function allowForSession(host: string, agent: string) {
  allowed.add(key(host, agent));
}

/** Whether the person allowed the agent for this session. */
export function allowedForSession(host: string, agent: string): boolean {
  return allowed.has(key(host, agent));
}

/** Forgets every Allow for this session (tests). */
export function forgetAllowed() {
  allowed.clear();
}

/** Whether a start of a needs the person's yes: marked no ZDR and not blessed. */
export function needsYes(a: AgentInfo | undefined): boolean {
  const z = agentNoZdr(a);
  return !!z && !z.blessed;
}

/** Whether a start of a on host is asked about first: it needs a yes and was not allowed for this session. */
export function startAsks(host: string, a: AgentInfo | undefined): boolean {
  return needsYes(a) && !allowedForSession(host, a!.name);
}

/** Whether a start of a on host carries the yes already given for this session. */
export function sessionYes(host: string, a: AgentInfo | undefined): boolean {
  return needsYes(a) && allowedForSession(host, a!.name);
}

/** An agent's choice label with its mark, as a model's row shows one: "Claude Code · no ZDR". */
export function withMark(label: string, a: AgentInfo | undefined): string {
  const z = agentNoZdr(a);
  return z ? `${label} · ${z.mark}` : label;
}
