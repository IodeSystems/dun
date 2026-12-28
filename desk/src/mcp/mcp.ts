// MCP servers and rules at a host's three scopes (docs/dun-acp.md "MCP,
// mcpx and rules (as built)"): the gateway's /mcp/ routes and the pure
// parts of the panel, so they are unit-tested. A secret (an env value, a
// header, a bearer) comes from the gateway masked and goes back masked when
// it was not changed; the desk never keeps one beyond the open panel, and
// never logs one.

import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import { gql, orOld, toLong } from "../gql/client";
import { SetMcpGlobalDocument, SetMcpProjectDocument, SetMcpSessionDocument } from "../gql/graphql";

export const MASK = "••••••••";

export interface ServerEntry {
  id: string;
  command?: string;
  args?: string[];
  env?: string[];
  url?: string;
  bearer?: string;
  headers?: Record<string, string>;
  image?: string;
  timeout?: number;
  description?: string;
  on?: boolean;
  disabled?: boolean;
  via?: string;
}

export interface ScopeConfig {
  path?: string;
  servers?: ServerEntry[];
  rules?: string;
}

export interface Resolved extends ServerEntry {
  isOn: boolean;
  inline: boolean;
  defScope: string;
  onScope: string;
  viaScope: string;
}

export interface MCPConfig {
  host: string;
  global: ScopeConfig;
  projects: ScopeConfig[];
  project?: ScopeConfig | null;
  projectPath?: string;
  session?: ScopeConfig | null;
  resolved?: Resolved[];
  dunctl: boolean;
  podman: boolean;
}

export type Scope = "global" | "project" | "session";

export interface Target {
  host: string;
  agent?: string;
  sessionId?: string;
  cwd?: string;
}

async function check(r: Response): Promise<Response> {
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  return r;
}

export async function fetchConfig(t: Target): Promise<MCPConfig> {
  const q = new URLSearchParams();
  if (t.agent && t.sessionId) {
    q.set("agent", t.agent);
    q.set("session", t.sessionId);
  }
  if (t.cwd) q.set("cwd", t.cwd);
  const r = await check(await gwFetch(hostPath(t.host, "mcp/config?" + q.toString()), { credentials: "same-origin" }));
  return r.json();
}

/** The route that saves scope (project: its folder; session: agent and id). */
export function saveRoute(scope: Scope, t: Target, projectPath?: string): string {
  if (scope === "global") return "mcp/global";
  if (scope === "project") return "mcp/project?path=" + encodeURIComponent(projectPath ?? "");
  return "mcp/session?" + new URLSearchParams({ agent: t.agent ?? "", session: t.sessionId ?? "" }).toString();
}

/** Saves scope's servers and rules: the mutation setMCPGlobal, setMCPProject or setMCPSession where the path serves /api/, else PUT saveRoute. */
export async function saveScope(host: string, scope: Scope, t: Target, projectPath: string | undefined, c: ScopeConfig): Promise<void> {
  const servers = c.servers ?? [];
  const rules = c.rules ?? "";
  // timeout is a Long: a string on the way in.
  const typed = servers.map(({ timeout, ...e }) => (timeout === undefined ? e : { ...e, timeout: toLong(timeout) }));
  await orOld(
    host,
    async () => {
      if (scope === "global") await gql(host, SetMcpGlobalDocument, { body: { servers: typed, rules } });
      else if (scope === "project") await gql(host, SetMcpProjectDocument, { body: { servers: typed, rules, path: projectPath ?? "" } });
      else await gql(host, SetMcpSessionDocument, { body: { servers: typed, rules, agent: t.agent ?? "", session: t.sessionId ?? "" } });
    },
    async () => {
      await check(
        await gwFetch(hostPath(host, saveRoute(scope, t, projectPath)), {
          method: "PUT",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ servers, rules }),
        }),
      );
    },
  );
}

/** What runs it: a command, a remote url, a container image, or nothing
 *  (a reference: dun's own server of that id). */
export type Kind = "command" | "url" | "image" | "reference";

export function kindOf(e: ServerEntry): Kind {
  if (e.command) return "command";
  if (e.url) return "url";
  if (e.image) return "image";
  return "reference";
}

export function isOn(e: ServerEntry): boolean | undefined {
  if (e.disabled) return false;
  return e.on;
}

/** The editor's fields, as text. */
export interface Form {
  id: string;
  kind: Kind;
  command: string;
  args: string; // one per line
  env: string; // KEY=value per line
  url: string;
  headers: string; // Name: value per line
  bearer: string;
  image: string;
  description: string;
  via: "inline" | "mcpx";
  on: "on" | "off" | "unset";
}

export function toForm(e?: ServerEntry): Form {
  const on = e ? isOn(e) : true;
  return {
    id: e?.id ?? "",
    kind: e ? kindOf(e) : "command",
    command: e?.command ?? "",
    args: (e?.args ?? []).join("\n"),
    env: (e?.env ?? []).join("\n"),
    url: e?.url ?? "",
    headers: Object.entries(e?.headers ?? {})
      .map(([k, v]) => `${k}: ${v}`)
      .join("\n"),
    bearer: e?.bearer ?? "",
    image: e?.image ?? "",
    description: e?.description ?? "",
    via: e?.via === "inline" ? "inline" : "mcpx",
    on: on === undefined ? "unset" : on ? "on" : "off",
  };
}

const lines = (s: string) =>
  s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

/** The entry a form makes, or the reason it cannot. */
export function fromForm(f: Form): ServerEntry | string {
  const id = f.id.trim();
  if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(id)) return "The id: letters, digits, '.', '_' and '-', up to 64.";
  const e: ServerEntry = { id };
  if (f.kind === "command") {
    if (!f.command.trim()) return "A command runs it.";
    e.command = f.command.trim();
    const args = lines(f.args);
    if (args.length) e.args = args;
  } else if (f.kind === "url") {
    if (!/^https?:\/\//.test(f.url.trim())) return "The url: http:// or https://.";
    e.url = f.url.trim();
    const hs: Record<string, string> = {};
    for (const l of lines(f.headers)) {
      const i = l.indexOf(":");
      if (i <= 0) return `A header is Name: value (${l.slice(0, 20)}…).`;
      hs[l.slice(0, i).trim()] = l.slice(i + 1).trim();
    }
    if (Object.keys(hs).length) e.headers = hs;
    if (f.bearer.trim()) e.bearer = f.bearer.trim();
  } else if (f.kind === "image") {
    if (!f.image.trim()) return "An image runs it (podman).";
    e.image = f.image.trim();
    const args = lines(f.args);
    if (args.length) e.args = args;
  }
  if (f.kind !== "url" && f.kind !== "reference") {
    const env = lines(f.env);
    for (const kv of env) if (kv.indexOf("=") <= 0) return `An env line is KEY=value (${kv.split("=")[0].slice(0, 20)}…).`;
    if (env.length) e.env = env;
  }
  if (f.description.trim()) e.description = f.description.trim();
  e.via = f.via;
  if (f.on !== "unset") e.on = f.on === "on";
  return e;
}

/** A line of a server, for the list: what runs it, no secret. below is
 *  the lower scope that defines a reference's server, if one does. */
export function summary(e: ServerEntry, below?: string): string {
  switch (kindOf(e)) {
    case "command":
      return [e.command, ...(e.args ?? [])].join(" ");
    case "url":
      return e.url ?? "";
    case "image":
      return "podman: " + e.image;
    default:
      return below ? `as defined at ${below}` : "dun's server of this id";
  }
}

/** entries with e put in place of the one with id (or added). */
export function upsert(entries: ServerEntry[], id: string | null, e: ServerEntry): ServerEntry[] {
  const out = entries.filter((x) => x.id !== (id ?? e.id) && x.id !== e.id);
  const at = id === null ? -1 : entries.findIndex((x) => x.id === id);
  if (at < 0) return [...out, e];
  out.splice(Math.min(at, out.length), 0, e);
  return out;
}

/** Whether a value is a secret shown masked. */
export const masked = (v: string) => v.includes(MASK);

/** A resolved server's line: where its definition, switch and via came from. */
export function resolvedLine(r: Resolved): string {
  const from = (s: string) => s || "default";
  const def = r.defScope ? `defined at ${r.defScope}` : "dun's own server";
  return `${r.isOn ? "on" : "off"} (${from(r.onScope || r.defScope)}) · ${r.inline ? "inline" : "mcpx"} (${from(r.viaScope)}) · ${def}`;
}
