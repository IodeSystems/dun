// A proposal as the person reviews it (docs/plan-format.md "Proposals"):
// its artifacts as a list, a link with its version, a text as a block
// that opens when asked (nothing opens by itself; once opened, the same
// file of the same session's next proposal, a revision, opens as it was
// left: the walks sent a note back and its revision came back closed, so
// the change was never seen before Approve), then what it is for and
// why, once. Plain lines, no boxes; the answer bar follows. On a desktop a
// text has "Open in a window": it alone, large, beside the discussion
// (store.openArtifact).

import { useState } from "react";
import * as store from "../store";
import type { PlanAsk } from "./plans";

// The text artifacts the person opened or closed, by host, session and file, for this page's life.
let opened: Record<string, boolean> = {};
export const resetOpenedForTest = () => (opened = {});

/** A text artifact's block: open as the person last left this file of this session. */
function TextBlock({ k, label, text }: { k: string; label: string; text?: string }) {
  const [open, setOpen] = useState(() => opened[k] ?? false);
  return (
    <details
      open={open}
      onToggle={(e) => {
        const o = (e.currentTarget as HTMLDetailsElement).open;
        opened[k] = o;
        setOpen(o);
      }}
    >
      <summary>{label}</summary>
      <pre className="obText">{text}</pre>
    </details>
  );
}

export function ProposalDoc({ a, showWhy = true, picked, onPick }: { a: PlanAsk; showWhy?: boolean; /** A review's: the items ticked, and the toggle. */ picked?: number[]; onPick?: (n: number, on: boolean) => void }) {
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
                <TextBlock k={`${a.host}\n${a.sessionId}\n${x.name || x.label}`} label={x.label} text={x.text} />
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
