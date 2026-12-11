// A row of thumbnails: a tool call's images, or a message's. The first few
// are shown, the rest behind "Show N more", so a call that names dozens of
// images does not load them all.

import { useState } from "react";
import { type ImageRef } from "./ref";
import { Thumb } from "./Thumb";

export const SHOWN = 4;

const keyOf = (r: ImageRef, i: number) => (r.kind === "path" ? r.path : r.kind === "url" ? r.url : "d") + ":" + i;

/** quiet: paths found in a tool's text; one that is no image there shows nothing. */
export function ImageStrip({ imgs, host, quiet = false }: { imgs: ImageRef[]; host: string; quiet?: boolean }) {
  const [all, setAll] = useState(false);
  if (imgs.length === 0) return null;
  const shown = all ? imgs : imgs.slice(0, SHOWN);
  return (
    <div className="imgStrip">
      {shown.map((r, i) => (
        <Thumb key={keyOf(r, i)} img={r} host={host} quiet={quiet} />
      ))}
      {imgs.length > shown.length && (
        <button type="button" className="tmore imgMore" onClick={() => setAll(true)}>
          Show {imgs.length - shown.length} more
        </button>
      )}
    </div>
  );
}
