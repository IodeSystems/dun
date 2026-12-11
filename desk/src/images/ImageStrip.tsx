// A tool call's images, or a message's. One is a thumbnail; two or more a
// compact grid of equal cells, each cropped to its cell (the viewer shows
// it whole): 2 side by side, 3 and 4 two by two, more three across (two on
// a phone). The first few are shown, the rest behind "Show N more", so a
// call that names dozens of images does not load them all.

import { useState } from "react";
import { type ImageRef } from "./ref";
import { gridCols } from "./set";
import { Thumb } from "./Thumb";

export const SHOWN = 4;

const keyOf = (r: ImageRef, i: number) => (r.kind === "path" ? r.path : r.kind === "url" ? r.url : "d") + ":" + i;

/** quiet: paths found in a tool's text (all of them, or those from quietFrom on);
 *  one that is no image there shows nothing. */
export function ImageStrip({ imgs, host, quiet = false, quietFrom }: { imgs: ImageRef[]; host: string; quiet?: boolean; quietFrom?: number }) {
  const [all, setAll] = useState(false);
  if (imgs.length === 0) return null;
  const shown = all ? imgs : imgs.slice(0, SHOWN);
  const grid = imgs.length > 1;
  const isQuiet = (i: number) => quiet || (quietFrom !== undefined && i >= quietFrom);
  return (
    <div className={grid ? "imgGrid" : "imgStrip"} style={grid ? ({ "--cols": gridCols(shown.length) } as React.CSSProperties) : undefined}>
      {shown.map((r, i) => (
        <Thumb key={keyOf(r, i)} img={r} host={host} quiet={isQuiet(i)} cell={grid} />
      ))}
      {imgs.length > shown.length && (
        <button type="button" className="tmore imgMore" onClick={() => setAll(true)}>
          Show {imgs.length - shown.length} more
        </button>
      )}
    </div>
  );
}
