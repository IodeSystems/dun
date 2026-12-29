// A proposal's edits as rows in its flow (docs/decisions.md "Correcting a
// proposal", Carl 2026-12-22): each revision one line, the version, its
// title old → new when that changed, the other fields it changed by name,
// who and when; what each field was and is now folded under it. A
// withdrawal is its reason. No boxes: type weight and spacing.

import { editChanges, type ProposalEdit } from "./plans";

/** "14:02" today, else "Dec 21 14:02" (UTC tests: TZ=UTC). */
function when(at: string, now = new Date()): string {
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return "";
  const t = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  return d.toDateString() === now.toDateString() ? t : d.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + t;
}

const BY: Record<string, string> = { agent: "by its agent", discussion: "in discussion", parent: "by the parent agent", person: "by you" };

/** Edit e in one line: "Revised in discussion, 14:02: v1 → v2: “old” → “new”; use changed". */
export function editHead(e: ProposalEdit, now?: Date): string {
  const at = when(e.at, now);
  const who = (e.kind === "withdrawn" ? "Withdrawn " : "Revised ") + (BY[e.by] ?? "by " + e.by) + (at ? ", " + at : "");
  if (e.kind === "withdrawn") return `${who}: ${e.reason ?? ""}`.trim();
  const ch = editChanges(e);
  const t = ch.find((c) => c.field === "title");
  const rest = ch.filter((c) => c.field !== "title").map((c) => c.field);
  let s = `${who}: v${e.version - 1} → v${e.version}`;
  if (t) s += `: “${t.was}” → “${t.now}”`;
  if (rest.length) s += (t ? "; " : ": ") + rest.join(", ") + " changed";
  if (!t && !rest.length) s += ": nothing visible changed";
  return s;
}

const WHO: Record<string, string> = { agent: "its agent", discussion: "its discussion", parent: "the parent agent", person: "you" };

/** A closed ask in one line: "Answered: you approved proposal pa80 (…)", "Withdrawn by you: the team does not need it", "Dropped with its step", "Decided: cards on wide screens" (a question its agent closed, decided for the person). */
export function closedLine(a: { status?: string; edits?: ProposalEdit[]; account?: string; answer?: { words: string } }): string {
  if (a.status === "answered") return "Answered: " + (a.answer?.words ?? "").replace(/^step [^:]+: /, ""); // docs/asks.md "Closed asks"
  if (a.status === "decided") return `Decided: ${a.account || "closed with no account"}`;
  const w = [...(a.edits ?? [])].reverse().find((e) => e.kind === "withdrawn");
  if (a.status === "withdrawn" || w) return `Withdrawn by ${WHO[w?.by ?? ""] ?? (w?.by || "its agent")}${w?.reason ? ": " + w.reason : ""}`;
  return "Dropped with its step";
}

export function ProposalEdits({ edits }: { edits: ProposalEdit[] }) {
  if (edits.length === 0) return null;
  return (
    <ol className="obEdits" aria-label="Edits">
      {edits.map((e, i) => {
        const ch = e.kind === "revised" ? editChanges(e) : [];
        return (
          <li key={i} className={"obEdit " + e.kind}>
            {ch.length === 0 ? (
              <span>{editHead(e)}</span>
            ) : (
              <details>
                <summary>{editHead(e)}</summary>
                <dl className="obEditFields">
                  {ch.map((c) => (
                    <div key={c.field}>
                      <dt>{c.field}</dt>
                      <dd>
                        <del>{c.was || "(none)"}</del>
                        <ins>{c.now || "(none)"}</ins>
                      </dd>
                    </div>
                  ))}
                </dl>
              </details>
            )}
          </li>
        );
      })}
    </ol>
  );
}
