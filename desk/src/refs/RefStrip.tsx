// The previews under a message or a tool's output (docs/dun-acp.md "Links
// resolve to previews"): of what scan.ts found and the host answered yes
// for, images as thumbnails (beside those the message's ![](…) already
// shows), an HTML file or a loopback page as a card that opens its
// preview. Text files and folders are links in the text only.

import { openBrowserAt } from "../browser/open";
import { portURL } from "../preview/open";
import { useContext, useMemo } from "react";
import { ImageStrip } from "../images/ImageStrip";
import type { ImageRef } from "../images/ref";
import { act, describe } from "./act";
import { RefAdderContext } from "./adder";
import { AddRef } from "./RefLink";
import { useAnswers, type Answer } from "./resolve";
import { scanOutput, scanProse, type Cand } from "./scan";
import "../preview/preview.css";

/** The candidates of a text, without a last word still being written (a streaming message). */
export function settled(cands: Cand[], text: string): Cand[] {
  if (/\s$/.test(text) || !cands.length) return cands;
  const last = cands[cands.length - 1];
  return text.trimEnd().endsWith(last.raw) ? cands.slice(0, -1) : cands;
}

const base = (p: string) => p.slice(p.lastIndexOf("/") + 1) || p;

export function RefStrip({ text, host, cwd, output = false, shown = [] }: { text: string; host: string; cwd: string; output?: boolean; shown?: string[] }) {
  const cands = useMemo(() => settled(output ? scanOutput(text) : scanProse(text), text), [text, output]);
  const answers = useAnswers(host, cwd, cands);
  const adder = useContext(RefAdderContext);
  const imgs: ImageRef[] = [];
  const cards: { c: Cand; a: Answer }[] = [];
  const seen = new Set(shown);
  cands.forEach((c, i) => {
    const a = answers[i];
    if (!a?.ok) return;
    const k = a.kind === "app" ? `app:${a.port}${a.urlPath}` : a.path!;
    if (seen.has(k)) return;
    seen.add(k);
    if (a.kind === "image" && !output) imgs.push({ kind: "path", path: a.path! });
    else if (a.kind === "html" || a.kind === "app") cards.push({ c, a });
  });
  if (!imgs.length && !cards.length) return null;
  return (
    <div className="refStrip">
      {imgs.length > 0 && <ImageStrip imgs={imgs} host={host} />}
      {cards.length > 0 && (
        <div className="refCards">
          {cards.map(({ c, a }) => (
            <span key={a.kind === "app" ? `${a.port}${a.urlPath}` : a.path} className="refCardAt">
            <button type="button" className="refCard" title={a.kind === "app" ? `Open http://localhost:${a.port}${a.urlPath} from ${host}: in your browser where it can, else a preview` : `Preview ${a.path} with its folder's CSS, scripts and images`} onClick={() => act(host, cwd, c, a)}>
              <span className={"refIcon" + (a.kind === "app" ? " app" : "")}>{a.kind === "app" ? ":" + a.port : "HTML"}</span>
              <span className="refText">
                <b>{a.kind === "app" ? `localhost:${a.port}${a.urlPath === "/" ? "" : a.urlPath}` : base(a.path!)}</b>
                <span>
                  {a.kind === "app" ? "" : a.path + " · "}
                  {describe(a, host)}
                  {a.proxied && <span className="refLive"> ●</span>}
                </span>
              </span>
            </button>
            {a.kind === "app" && (
              <button type="button" className="refCo" title={`Open it in ${host}'s browser, which the agent can see and drive with you`} onClick={() => void openBrowserAt(host, portURL(a.port!, a.urlPath))}>
                Co-browse
              </button>
            )}
            {adder && <AddRef adder={adder} refPath={a.kind === "app" ? `http://localhost:${a.port}${a.urlPath ?? ""}` : a.path!} />}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}
