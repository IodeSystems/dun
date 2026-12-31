// A proposal as the person reviews it (docs/plan-format.md "Proposals";
// docs/decisions.md "What opens: the signal of the thing in focus", Carl
// 2026-12-20: "high itemized signal for the thing in focus or desired, low
// visual complexity, and the ability to investigate the process of how it
// was made and refinements"). It leads with what it is, itemized by type
// weight and spacing, no boxes: What (each artifact: a file by its name, a
// link at its version), On Approve (its use: what approving does), Changed
// (a revision: the lines that differ from the version before it, as this
// page saw it), Why, In reply to. Then each text in full, open: it is the
// thing decided on, shown by its type (artifact/TextShown.tsx: a page
// drawn, Markdown rendered, an SVG as an image, with Source; the rest as
// it is). Changed and the earlier version are the source's. Its earlier version is folded under it, one click
// away; how it was made (the owner's tool calls, the discussion) is the
// chat's and the discussion's, folded there. On a desktop a text has "Open
// in a window": it alone, large, beside the discussion (store.openArtifact);
// on a phone a page's name opens it, the whole screen.
// A review's proposal (a.review) keeps its ticked items, each text folded:
// its items are the list it leads with.

import { useEffect } from "react";
import { lineDiff, type DiffLine } from "../artifact/diff";
import * as store from "../store";
import type { ArtifactView, PlanAsk } from "./plans";
import { ProposalEdits } from "./ProposalEdits";
import { TextShown } from "../artifact/TextShown";
import { textKind } from "../artifact/kind";

// The texts this page has seen proposed, by host, session and file, oldest
// first: a later proposal of the same file is a revision of it. For this
// page's life (a reload sees the revision without what it changed).
let seen: Record<string, { id: string; text: string }[]> = {};
export const resetSeenForTest = () => (seen = {});

const keyOf = (a: PlanAsk, x: ArtifactView) => `${a.host}\n${a.sessionId}\n${x.name || x.label}`;

/** The text artifact x of a was proposed before as: the latest earlier text that differs, or undefined. */
function before(a: PlanAsk, x: ArtifactView): string | undefined {
  const h = seen[keyOf(a, x)] ?? [];
  for (let i = h.length - 1; i >= 0; i--) if (h[i].id !== a.id && h[i].text !== x.text) return h[i].text;
  return undefined;
}

/** The lines a revision added and removed (none kept), at most max. */
export function changedLines(was: string, now: string, max = 6): DiffLine[] {
  return (lineDiff(was, now) ?? []).filter((l) => l.op !== "same" && l.text.trim() !== "").slice(0, max);
}

export function ProposalDoc({ a, showWhy = true, picked, onPick }: { a: PlanAsk; showWhy?: boolean; /** A review's: the items ticked, and the toggle. */ picked?: number[]; onPick?: (n: number, on: boolean) => void }) {
  const arts = a.artifacts ?? [];
  const phone = store.useStore((s) => s.phone);
  // Seen now: the next proposal of the same file compares with this one.
  useEffect(() => {
    for (const x of arts) {
      if (x.link || x.text === undefined) continue;
      const k = keyOf(a, x);
      const h = seen[k] ?? [];
      if (!h.some((e) => e.id === a.id)) seen = { ...seen, [k]: [...h, { id: a.id, text: x.text }] };
    }
  }, [a.id, a.host, a.sessionId, arts]);
  if (a.review) return <ReviewDoc a={a} showWhy={showWhy} picked={picked} onPick={onPick} />;
  const texts = arts.map((x, i) => ({ x, i, was: x.link ? undefined : before(a, x) })).filter((t) => !t.x.link);
  const changes = texts.flatMap((t) => (t.was !== undefined && t.x.text !== undefined ? [{ name: t.x.name || t.x.label, lines: changedLines(t.was, t.x.text) }] : []));
  return (
    <div className="obDoc">
      <dl className="obFacts">
        <dt>What</dt>
        <dd>
          <ul className="obArts" aria-label="Artifacts">
            {arts.map((x, i) => (
              <li key={i} className="obArt">
                {x.link ? (
                  <>
                    <a href={x.link} target="_blank" rel="noreferrer" className="plLink obName">
                      {x.name || x.link}
                    </a>{" "}
                    <span className="muted">at version {x.version}</span>
                  </>
                ) : (
                  <span className="obName">{x.name || x.label}</span>
                )}
              </li>
            ))}
          </ul>
        </dd>
        {a.use && (
          <>
            <dt>On Approve</dt>
            <dd className="obUse">{a.use}</dd>
          </>
        )}
        {changes.length > 0 && (
          <>
            <dt>Changed</dt>
            <dd className="obChanged">
              {changes.map((c) =>
                c.lines.length === 0 ? (
                  <p key={c.name}>{changes.length > 1 ? c.name + ": " : ""}only its spacing</p>
                ) : (
                  <ul key={c.name} aria-label={"What changed in " + c.name}>
                    {c.lines.map((l, j) => (
                      <li key={j} className={l.op}>
                        <span className="obOp">{l.op === "add" ? "+" : "\u2212"}</span> {l.text}
                      </li>
                    ))}
                  </ul>
                ),
              )}
            </dd>
          </>
        )}
        {showWhy && a.why && (
          <>
            <dt>Why</dt>
            <dd className="obWhy">{a.why}</dd>
          </>
        )}
        {a.inReplyTo && (
          <>
            <dt>In reply to</dt>
            <dd className="obReply">{a.inReplyTo}</dd>
          </>
        )}
        {(a.edits?.length ?? 0) > 0 && (
          <>
            <dt>Revised</dt>
            <dd>
              <ProposalEdits edits={a.edits!} />
            </dd>
          </>
        )}
      </dl>
      {texts.map(({ x, i, was }) => (
        <div key={i} className="obTextArt">
          <TextShown
            name={x.name || x.label}
            text={x.text ?? ""}
            mime={x.mime}
            host={a.host}
            cwd={a.cwd}
            lead={
              phone && textKind(x.name || x.label, x.mime, x.text) === "html" ? (
                // A phone's page: its frame has no grip (a drag fights the chat's scroll); its name opens it in its window, the whole screen.
                <button type="button" className="plLink obName" title="Open the page, the whole screen" onClick={() => store.openArtifact(a.host, a.id, i, x.name || x.label)}>
                  {x.name || x.label}
                </button>
              ) : (
                texts.length > 1 && <span className="obName">{x.name || x.label}</span>
              )
            }
            trail={!phone && <OpenInWindow onOpen={() => store.openArtifact(a.host, a.id, i, x.name || x.label)} />}
          />
          {was !== undefined && (
            <details className="obEarlier">
              <summary>The version before</summary>
              <pre className="obText">{was}</pre>
            </details>
          )}
        </div>
      ))}
    </div>
  );
}

/** A review's proposal: its items, each ticked to approve, a text folded under its name; then what it is for and why. */
function ReviewDoc({ a, showWhy, picked, onPick }: { a: PlanAsk; showWhy: boolean; picked?: number[]; onPick?: (n: number, on: boolean) => void }) {
  const arts = a.artifacts ?? [];
  const itemN = (i: number) => a.review?.items[i]?.n;
  const phone = store.useStore((s) => s.phone);
  return (
    <div className="obDoc">
      <ul className="obArts" aria-label="Artifacts">
        {arts.map((x, i) => (
          <li key={i} className="obArt">
            {onPick && itemN(i) !== undefined && (
              <input type="checkbox" className="obPick" aria-label={`Approve ${x.label}`} checked={picked?.includes(itemN(i)!) ?? true} onChange={(e) => onPick(itemN(i)!, e.target.checked)} />
            )}
            {x.link ? (
              <>
                <a href={x.link} target="_blank" rel="noreferrer" className="plLink">
                  {x.name || x.link}
                </a>{" "}
                <span className="muted">at version {x.version}</span>
              </>
            ) : (
              <span className="obTextArt">
                <details>
                  <summary>{x.label}</summary>
                  <TextShown name={x.name || x.label} text={x.text ?? ""} mime={x.mime} host={a.host} cwd={a.cwd} />
                </details>
                {!phone && <OpenInWindow onOpen={() => store.openArtifact(a.host, a.id, i, x.name || x.label)} />}
              </span>
            )}
          </li>
        ))}
      </ul>
      {a.use && <p className="obUse">For: {a.use}</p>}
      {a.inReplyTo && <p className="obReply">In reply to {a.inReplyTo}</p>}
      {showWhy && a.why && <p className="obWhy">Why: {a.why}</p>}
    </div>
  );
}

/** The quiet link that opens an artifact in a window of its own. */
export function OpenInWindow({ onOpen }: { onOpen: () => void }) {
  return (
    <button
      type="button"
      className="plLink obOpen"
      title="In a window of its own, beside this one; its pop-out moves it to a browser window"
      onClick={onOpen}
    >
      Open in a window
    </button>
  );
}
