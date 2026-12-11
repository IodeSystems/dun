// Browser profiles on a host (internal/acpgw/browserprofile.go): named,
// persistent browser profiles, each with its logins, its engine and the
// agents allowed to use it without asking. /h/<host>/browser/profiles.

import { hostPath } from "../hosts";
import { gwFetch } from "../net";

export interface ProfileInfo {
  name: string;
  engine?: string;
  agents: string[];
  created: string;
  open: boolean; // its browser runs
  windows: number;
}

export interface ProfilesAnswer {
  profiles: ProfileInfo[];
  engines: { name: string; found: boolean }[];
  throwaway: string; // throwaway windows' engine
  profileDefault: string; // a new profile's
  profilesOK: boolean; // false: the gateway keeps none (no home, or attached to a running browser)
}

async function call<T>(host: string, path: string, init?: RequestInit): Promise<T> {
  const r = await gwFetch(hostPath(host, "browser/profiles" + path), { credentials: "same-origin", ...init });
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  return r.status === 204 ? (undefined as T) : r.json();
}

export const listProfiles = (host: string) => call<ProfilesAnswer>(host, "");

export const createProfile = (host: string, name: string, engine?: string) =>
  call<ProfileInfo>(host, "", { method: "POST", body: JSON.stringify({ name: name.trim(), engine: engine || undefined }) });

export const patchProfile = (host: string, name: string, patch: { name?: string; agents?: string[]; engine?: string }) =>
  call<ProfileInfo>(host, "/" + encodeURIComponent(name), { method: "PATCH", body: JSON.stringify(patch) });

export const deleteProfile = (host: string, name: string) => call<void>(host, "/" + encodeURIComponent(name), { method: "DELETE" });

/** Why name cannot be a profile's (the gateway's rule), or null. */
export function profileNameError(name: string): string | null {
  const n = name.trim();
  if (!n) return "Give it a name.";
  if (n.length > 64) return "At most 64 characters.";
  if (!/^[A-Za-z0-9][A-Za-z0-9 _.-]*$/.test(n) || n.endsWith(".")) return "Letters, digits, spaces, '.', '_' and '-', starting with a letter or digit.";
  return null;
}

/** The agents to offer for a profile's list: the host's, then any the list names that the host no longer runs. */
export function agentChoices(hostAgents: string[], allowed: string[]): { name: string; allowed: boolean }[] {
  const names = [...new Set([...hostAgents, ...allowed])];
  return names.map((name) => ({ name, allowed: allowed.includes(name) }));
}
