// A session's outbox setting (docs/sessions.md "The outbox";
// internal/outbox): on, what publishes as the person (a message, a mail,
// a comment, a PR, a page) goes out only as an outbox item they approved,
// and the host's publish gate refuses any other such call; off, neither.
// Picked for a new session beside its profile, any agent's, and fixed for
// the session. The person's default is a setting: the desk's own
// (localStorage "dunacp.outbox", the last one picked), else the host's
// (dun's config.json outbox), which a start naming none gets.

export const OUTBOX = ["on", "off"] as const;

/** The choice that names none: the host's default. */
export const HOST_DEFAULT = "";

const KEY = "dunacp.outbox";

/** The person's default: "on", "off", or HOST_DEFAULT. */
export function defaultOutbox(): string {
  try {
    const v = localStorage.getItem(KEY) ?? "";
    return (OUTBOX as readonly string[]).includes(v) ? v : HOST_DEFAULT;
  } catch {
    return HOST_DEFAULT;
  }
}

/** Sets the person's default (HOST_DEFAULT clears it). */
export function setDefaultOutbox(v: string) {
  try {
    if ((OUTBOX as readonly string[]).includes(v)) localStorage.setItem(KEY, v);
    else localStorage.removeItem(KEY);
  } catch {
    /* private mode: the host's default */
  }
}

/** What a session/new's _meta.dun carries for choice v: nothing for the host's default. */
export const outboxMeta = (v: string): { outbox?: boolean } => (v === "on" ? { outbox: true } : v === "off" ? { outbox: false } : {});
