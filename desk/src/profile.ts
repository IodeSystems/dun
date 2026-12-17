// A session's work-style profile (docs/sessions.md "Profiles";
// internal/workstyle): vanilla (the plain agent) or task-driver (the
// modes, the nudges, tracked steps and sub-agents doing the churn). Picked
// for a new session, any agent's: dun runs it, and dun-acp's gateway puts
// it in another agent's instructions. Fixed for the session. The person's
// default is a setting: the desk's own (localStorage "dunacp.profile", the
// last one picked), else the host's (dun's config.json profile), which a
// start naming none gets.

export const PROFILES = ["vanilla", "task-driver"] as const;
export type Profile = (typeof PROFILES)[number];

/** The choice that names no profile: the host's default. */
export const HOST_DEFAULT = "";

const KEY = "dunacp.profile";

/** The person's default: a profile, or HOST_DEFAULT. */
export function defaultProfile(): string {
  try {
    const v = localStorage.getItem(KEY) ?? "";
    return (PROFILES as readonly string[]).includes(v) ? v : HOST_DEFAULT;
  } catch {
    return HOST_DEFAULT;
  }
}

/** Sets the person's default (HOST_DEFAULT clears it). */
export function setDefaultProfile(p: string) {
  try {
    if ((PROFILES as readonly string[]).includes(p)) localStorage.setItem(KEY, p);
    else localStorage.removeItem(KEY);
  } catch {
    /* private mode: the host's default */
  }
}

/** What a session/new's _meta.dun carries for profile p: nothing for the host's default. */
export const profileMeta = (p: string): { profile?: string } => ((PROFILES as readonly string[]).includes(p) ? { profile: p } : {});
