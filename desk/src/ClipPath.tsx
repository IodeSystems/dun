// A folder path cut from the left (Carl 2026-12-12: "should clip dir the
// other way"): its end is what tells folders apart, so a narrow place
// shows "…iodesystems/dun", never "~/local/src/…". CSS does it at any
// width (.clipL in styles.css: right-to-left so the start overflows, the
// path isolated left-to-right inside so its slashes keep their places);
// the whole path is the tooltip.

import { tilde } from "./hosts";

export function ClipPath({ path, home, className = "" }: { path: string; home?: string; className?: string }) {
  const shown = tilde(path, home) || path;
  return (
    <span className={"clipL" + (className ? " " + className : "")} title={path}>
      <bdi>{shown}</bdi>
    </span>
  );
}
