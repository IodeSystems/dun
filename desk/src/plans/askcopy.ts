// An ask as the document pane and the headers show it (PlansWin.tsx, AskFullView.tsx).

import type { WorkingCopy } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { folderName } from "../hosts";
import { pickURL, type PlanAsk } from "./plans";

/** An ask's working copy as the document pane shows it: the doc's text, the image set, an outbox item's text; none for a question alone or a draft (reviewed where it lives). */
export function askCopy(a: PlanAsk): WorkingCopy | undefined {
  if (a.kind === "approve") return { kind: a.docFormat === "markdown" ? "markdown" : "text", name: a.doc ? baseName(a.doc) : undefined, text: a.docText ?? "", rev: a.rev, original: a.original };
  if (a.kind === "choose") return { kind: "images", paths: a.picks, route: (n) => pickURL(a.host, a.id, n), rev: a.rev, originalNames: a.originalPicks };
  if (a.kind === "outbox" && a.outbox?.mode === "text") return { kind: "text", name: "to " + a.outbox.to, text: a.outbox.text ?? "", rev: a.outbox.rev, original: a.outbox.original };
  return undefined;
}

/** An ask's kind in words. */
export const kindWords = (a: PlanAsk) => (a.kind === "outbox" ? "outbox" : a.kind === "clarify" ? "clarify" : a.kind);

/** "Launch the beta site · step 5 · choose". */
export const askHead = (a: PlanAsk) => [a.goal || folderName(a.cwd), "step " + a.step, kindWords(a)].join(" · ");
