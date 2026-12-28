// A path or loopback URL in a message (docs/dun-acp.md "Links resolve to
// previews"): text until the session's host says it can show it, then a
// link that opens it (act.ts; an image in the viewer). A path the host
// will not open stays quiet text, and hover, focus or a long press shows
// the host's reason ("Not found on box"). An explicit Markdown link keeps
// its fallback (the editor, a new tab) while asked, when the host did not
// answer, and for a loopback URL the host says no to.

import { useContext, useId, useRef, useState, type ReactNode } from "react";
import { Viewer } from "../images/Viewer";
import { act, whyWords } from "./act";
import { ResOpenContext } from "./adder";
import { useAnswer } from "./resolve";
import type { Cand } from "./scan";
import "../preview/preview.css";

export function RefLink({ cand, host, cwd, children, fallback }: { cand: Cand; host: string; cwd: string; children?: ReactNode; fallback?: ReactNode }) {
  const a = useAnswer(host, cwd, cand);
  const [viewing, setViewing] = useState(false);
  const res = useContext(ResOpenContext);
  if (a && !a.ok && cand.kind === "path" && !(fallback && a.why === "not answered")) return <NoOpen why={whyWords(a.why, host)}>{children}</NoOpen>;
  if (!a?.ok) return <>{fallback ?? children}</>;
  const what = a.kind === "app" ? `localhost:${a.port}${a.urlPath ?? ""}` : (a.path ?? "");
  const verb = res && (a.kind === "text" || a.kind === "html") ? "Open, with its own chat," : a.kind === "image" ? "View" : a.kind === "html" || a.kind === "app" ? "Preview" : a.kind === "text" ? "Edit" : "Show";
  return (
    <>
      <a
        href={"#" + what}
        className="refLink"
        data-kind={a.kind}
        title={`${verb} ${what}${cand.kind === "path" && cand.line ? ":" + cand.line : ""} on ${host}`}
        onClick={(e) => {
          e.preventDefault();
          if (a.kind === "image") setViewing(true);
          else if ((a.kind === "text" || a.kind === "html") && res && a.path) res(a.path); // a tab of its chat, with its own chat
          else act(host, cwd, cand, a);
        }}
      >
        {children}
      </a>
      {viewing && <Viewer set={[{ img: { kind: "path", path: a.path! }, host, at: -1 }]} start={0} onClose={() => setViewing(false)} />}
    </>
  );
}

/** How long a touch is held before the reason shows. */
const LONG_PRESS_MS = 450;

/** A path the host will not open: quiet text, its reason shown on hover, focus or a long press. Nothing opens it. */
function NoOpen({ why, children }: { why: string; children?: ReactNode }) {
  const [shown, setShown] = useState(false);
  const press = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const id = useId();
  const stop = () => clearTimeout(press.current);
  return (
    <span
      className="refNo"
      tabIndex={0}
      aria-describedby={id}
      onMouseEnter={() => setShown(true)}
      onMouseLeave={() => setShown(false)}
      onFocus={() => setShown(true)}
      onBlur={() => setShown(false)}
      onPointerDown={(e) => {
        if (e.pointerType !== "touch") return;
        stop();
        press.current = setTimeout(() => setShown(true), LONG_PRESS_MS);
      }}
      onPointerUp={stop}
      onPointerCancel={stop}
    >
      {children}
      <span role="tooltip" id={id} className="refWhy" hidden={!shown}>
        {why}
      </span>
    </span>
  );
}
