// The desk's policy for Generative Markdown (flowdown's widgets: <form>,
// <input>, <button>, <state>, …) and what a widget's send becomes. A reply
// is text the agent wrote, so what it may do is the host's to say:
//
//   send    ask: the desk shows the message and the person sends it (or not)
//   state   allow: the values stay in the page (nothing leaves it)
//   action  deny, but app.copy(text): to the clipboard
//
// Nothing a widget does fetches or runs code: flowdown evaluates its own
// small expression language with a step budget, and the message's links
// and images go through the desk's own (Markdown.tsx).

import type { WidgetEvent, WidgetPolicy, WidgetVerdict } from "@localix-ai/flowdown/widgets";

/** The app actions a reply may call. */
export const ALLOWED_ACTIONS = ["copy"] as const;

export function decide(e: WidgetEvent): WidgetVerdict {
  switch (e.type) {
    case "send":
      return "ask";
    case "state":
      return "allow";
    case "action":
      return (ALLOWED_ACTIONS as readonly string[]).includes(e.name) ? "allow" : "deny";
    default:
      return "deny";
  }
}

/** The policy, with the desk's way of asking the person about a send. */
export function policy(confirm: (e: WidgetEvent) => Promise<boolean>): WidgetPolicy {
  return { actions: ALLOWED_ACTIONS, decide, confirm };
}

type Value = unknown;

function said(v: Value): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v.replace(/\s*\n\s*/g, " ");
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  if (Array.isArray(v)) return v.map(said).join(", ");
  return JSON.stringify(v);
}

/** A send as the person's message: its text, then its data a line a value. */
export function sendMessage(text: string, data?: Record<string, Value>): string {
  const lines = [text.trim()];
  const keys = data ? Object.keys(data) : [];
  if (keys.length) lines.push(...keys.map((k) => `- ${k}: ${said(data![k])}`));
  return lines.filter(Boolean).join("\n");
}

/** FNV-1a, base 36: names a message's widgets in the desk's record. */
export function hashOf(text: string): string {
  let h = 2166136261;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h.toString(36);
}

/**
 * What this desk sent from a message's widgets, and the values they had:
 * a reload shows them as they were sent. Kept in localStorage, by the
 * session and the message's text; another desk shows them open.
 */
export interface Sent {
  text: string;
  state: Record<string, Value>;
}

const recordKey = (skey: string, message: string) => `dun.mdw.${skey}.${hashOf(message)}`;

export function sentFor(skey: string, message: string): Sent | null {
  try {
    const v = JSON.parse(localStorage.getItem(recordKey(skey, message)) ?? "null");
    return v && typeof v.text === "string" ? v : null;
  } catch {
    return null;
  }
}

export function recordSent(skey: string, message: string, sent: Sent) {
  try {
    localStorage.setItem(recordKey(skey, message), JSON.stringify(sent));
  } catch {
    /* private mode, or full: it shows open after a reload */
  }
}
