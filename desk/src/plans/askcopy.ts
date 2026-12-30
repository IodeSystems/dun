// An ask as the document pane and the headers show it (AskCard.tsx, AskFullView.tsx).

import { useState } from "react";
import type { WorkingCopy } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { textKind } from "../artifact/kind";
import { folderName } from "../hosts";
import { pickURL, picksImages, type PlanAsk } from "./plans";

/** An ask's working copy as the document pane shows it: the doc's text, the image set; none for a question alone or a proposal (ProposalDoc.tsx lists its artifacts). */
export function askCopy(a: PlanAsk): WorkingCopy | undefined {
  if (a.live) return undefined; // the request's own content (AskCard.tsx)
  if (a.kind === "approve" && a.docText !== undefined) return { kind: a.docFormat === "markdown" ? "markdown" : "text", name: a.doc ? baseName(a.doc) : undefined, text: a.docText, rev: 0 };
  if (picksImages(a)) return { kind: "images", paths: a.picks, route: (n) => pickURL(a.host, a.id, n), rev: 0 };
  return undefined;
}

/**
 * An approve ask's document as the person reads it: the text first shown
 * is pinned. A revision on screen (its text changed while open) shows as
 * revised, with what changed from the text first shown, and is unread
 * until the person opens what changed or scrolls it (read): Approve waits
 * on that, and approves the text on screen then (its hash, answerBody's
 * shown).
 */
export function useShownCopy(a?: PlanAsk): { copy?: WorkingCopy; unread: boolean; read: () => void } {
  const now = { id: a?.id, first: a?.docText, read: a?.docText };
  const [seen, setSeen] = useState<{ id?: string; first?: string; read?: string }>(now);
  let s = seen;
  if (s.id !== now.id || (s.first === undefined && now.first !== undefined)) {
    s = now; // another ask, or its text now here: what is first shown
    setSeen(s);
  }
  const base = a && askCopy(a);
  const text = base && base.kind !== "images" ? base : undefined;
  const revised = !!text && s.first !== undefined && text.text !== s.first;
  const copy = revised && text ? { ...text, rev: 1, original: s.first } : base;
  const unread = revised && text.text !== s.read;
  return { copy, unread, read: () => void (unread && setSeen({ ...s, read: text.text })) };
}

/** An ask's kind in words: a live permission is "permission", a live form "question". */
export const kindWords = (a: PlanAsk) => (a.live ? (a.live.method === "elicitation/create" ? "question" : "permission") : (a.artifacts?.length ?? 0) > 0 ? "proposal" : a.kind);

/** "Launch the beta site · step 5 · choose"; a live one, "site · permission". */
export const askHead = (a: PlanAsk) => [a.goal || folderName(a.cwd) || a.name || "", a.step ? "step " + a.step : "", kindWords(a)].filter(Boolean).join(" · ");

/**
 * What an artifact window shows (artifact/ArtifactWin.tsx): a proposal's
 * text artifact n, shown by its type (artifact/kind.ts: its MIME type,
 * else its name's extension, else sniffed); n < 0 is
 * an approve ask's document (askCopy). None when there is no such text.
 */
export function artifactCopy(a: PlanAsk, n: number): WorkingCopy | undefined {
  if (n < 0) {
    const c = askCopy(a);
    return c && c.kind !== "images" ? c : undefined;
  }
  const x = a.artifacts?.[n];
  if (!x || x.text === undefined) return undefined;
  const name = x.name || x.label;
  return { kind: textKind(name, x.mime, x.text), name, text: x.text, rev: 0 };
}
