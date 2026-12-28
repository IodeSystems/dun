// Browsers on a host (internal/acpgw/browsernamed.go): named, persistent
// browsers, each with its logins, its engine and the agents allowed to use
// it without asking ("browser profiles" until 2026-12-17).
// /h/<host>/browser/browsers; /browser/profiles on a host from before
// then, whose answer names them profiles (toBrowsers reads either).

import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import { b64, utf8 } from "../relay/bytes";
import type { Ask } from "../relay/log";

export interface NamedBrowser {
  name: string;
  engine?: string;
  agents: string[];
  created: string;
  open: boolean; // its browser runs
  windows: number;
}

export interface BrowsersAnswer {
  browsers: NamedBrowser[];
  engines: { name: string; found: boolean }[];
  throwaway: string; // throwaway windows' engine
  browserDefault: string; // a new browser's
  browsersOK: boolean; // false: the gateway keeps none (no home, or attached to a running browser)
}

async function call<T>(host: string, path: string, init?: RequestInit): Promise<T> {
  let r = await gwFetch(hostPath(host, "browser/browsers" + path), { credentials: "same-origin", ...init });
  if (r.status === 404) r = await gwFetch(hostPath(host, "browser/profiles" + path), { credentials: "same-origin", ...init }); // a host from before 2026-12-17
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  return r.status === 204 ? (undefined as T) : r.json();
}

/** A list answer, from either name of its fields (profiles, profileDefault, profilesOK before 2026-12-17). */
export function toBrowsers(j: any): BrowsersAnswer {
  return {
    browsers: j?.browsers ?? j?.profiles ?? [],
    engines: j?.engines ?? [],
    throwaway: j?.throwaway ?? "",
    browserDefault: j?.browserDefault ?? j?.profileDefault ?? "",
    browsersOK: j?.browsersOK ?? j?.profilesOK ?? false,
  };
}

export const listBrowsers = async (host: string) => toBrowsers(await call<any>(host, ""));

export const createBrowser = (host: string, name: string, engine?: string) =>
  call<NamedBrowser>(host, "", { method: "POST", body: JSON.stringify({ name: name.trim(), engine: engine || undefined }) });

export const patchBrowser = (host: string, name: string, patch: { name?: string; agents?: string[]; engine?: string }) =>
  call<NamedBrowser>(host, "/" + encodeURIComponent(name), { method: "PATCH", body: JSON.stringify(patch) });

export const deleteBrowser = (host: string, name: string) => call<void>(host, "/" + encodeURIComponent(name), { method: "DELETE" });

/** Why name cannot be a browser's (the gateway's rule), or null. */
export function browserNameError(name: string): string | null {
  const n = name.trim();
  if (!n) return "Give it a name.";
  if (n.length > 64) return "At most 64 characters.";
  if (!/^[A-Za-z0-9][A-Za-z0-9 _.-]*$/.test(n) || n.endsWith(".")) return "Letters, digits, spaces, '.', '_' and '-', starting with a letter or digit.";
  return null;
}

/** The agents to offer for a browser's list: the host's, then any the list names that the host no longer runs. */
export function agentChoices(hostAgents: string[], allowed: string[]): { name: string; allowed: boolean }[] {
  const names = [...new Set([...hostAgents, ...allowed])];
  return names.map((name) => ({ name, allowed: allowed.includes(name) }));
}

/** A host's browser settings (internal/acpgw/browserscript.go, /browser/settings): subject is the system change that turns scripts on (none: the host is in no system, or is from before the person's approval). null from a host from before 2026-12-28. */
export interface BrowserSettings {
  scriptsAnySite: boolean;
  subject?: string;
  system?: boolean;
}

export async function getBrowserSettings(host: string): Promise<BrowserSettings | null> {
  const r = await gwFetch(hostPath(host, "browser/settings"), { credentials: "same-origin" });
  if (r.status === 404) return null;
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  return r.json();
}

/** Turns a host's "Agents may run scripts on any site" off. On is the person's approved system change (scriptsAsk), never a PATCH. */
export async function scriptsOff(host: string): Promise<void> {
  const r = await gwFetch(hostPath(host, "browser/settings"), { method: "PATCH", credentials: "same-origin", body: JSON.stringify({ scriptsAnySite: false }) });
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
}

/** The system change that turns "Agents may run scripts on any site" on at a host (op set of its subject; request names this grant). */
export function scriptsAsk(subject: string, request: string, summary: string): Ask {
  return { op: "set", subject, value: b64(utf8(JSON.stringify({ on: true, request, summary }))) };
}
