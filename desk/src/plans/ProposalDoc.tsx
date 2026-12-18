// A proposal as the person reviews it (docs/plan-format.md "Proposals"):
// its artifacts as a list, a link with its version, a text as a block
// that opens when asked (nothing opens by itself), then what it is for and
// why, once. Plain lines, no boxes; the answer bar follows. On a desktop a
// text has "Open in a window": it alone, large, beside the discussion
// (store.openArtifact).

import * as store from "../store";
import type { PlanAsk } from "./plans";

export function ProposalDoc({ a, showWhy = true }: { a: PlanAsk; showWhy?: boolean }) {
  const arts = a.artifacts ?? [];
  const phone = store.useStore((s) => s.phone);
  return (
    <div className="obDoc">
      <ul className="obArts" aria-label="Artifacts">
        {arts.map((x, i) => (
          <li key={i} className="obArt">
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
                  <pre className="obText">{x.text}</pre>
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
