// An ask as the document pane and the headers show it (AskCard.tsx, AskFullView.tsx).

import type { WorkingCopy } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { folderName } from "../hosts";
import { pickURL, picksImages, type PlanAsk } from "./plans";

/** An ask's working copy as the document pane shows it: the doc's text, the image set, an outbox item's text; none for a question alone or a draft (reviewed where it lives). */
export function askCopy(a: PlanAsk): WorkingCopy | undefined {
  if (a.live) return undefined; // the request's own content (AskCard.tsx)
  if (a.kind === "approve" && a.docText !== undefined) return { kind: a.docFormat === "markdown" ? "markdown" : "text", name: a.doc ? baseName(a.doc) : undefined, text: a.docText, rev: 0 };
  if (picksImages(a)) return { kind: "images", paths: a.picks, route: (n) => pickURL(a.host, a.id, n), rev: 0 };
  if (a.kind === "outbox" && a.outbox?.mode === "text") return { kind: "text", name: "to " + a.outbox.to, text: a.outbox.text ?? "", rev: a.outbox.rev, original: a.outbox.original };
  return undefined;
}

/** An ask's kind in words: a live permission is "permission", a live form "question". */
export const kindWords = (a: PlanAsk) => (a.live ? (a.live.method === "elicitation/create" ? "question" : "permission") : a.kind);

/** "Launch the beta site · step 5 · choose"; a live one, "site · permission". */
export const askHead = (a: PlanAsk) => [a.goal || folderName(a.cwd) || a.name || "", a.step ? "step " + a.step : "", kindWords(a)].filter(Boolean).join(" · ");
