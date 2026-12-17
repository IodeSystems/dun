// An ask as the document pane and the headers show it (PlansWin.tsx, AskFullView.tsx).

import type { WorkingCopy } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { folderName } from "../hosts";
import { pickURL, type PlanAsk } from "./plans";

/** An ask's working copy as the document pane shows it: the doc's text, or the image set; none for a question alone. */
export function askCopy(a: PlanAsk): WorkingCopy | undefined {
  if (a.kind === "approve") return { kind: a.docFormat === "markdown" ? "markdown" : "text", name: a.doc ? baseName(a.doc) : undefined, text: a.docText ?? "", rev: a.rev, original: a.original };
  if (a.kind === "choose") return { kind: "images", paths: a.picks, route: (n) => pickURL(a.host, a.id, n), rev: a.rev, originalNames: a.originalPicks };
  return undefined;
}

/** "Launch the beta site · step 5 · choose". */
export const askHead = (a: PlanAsk) => [a.goal || folderName(a.cwd), "step " + a.step, a.kind].join(" · ");
