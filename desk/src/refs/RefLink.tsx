// A path or loopback URL in a message (docs/dun-acp.md "Links resolve to
// previews"): text until the session's host says it can show it, then a
// link that opens it (act.ts; an image in the viewer). An explicit
// Markdown link keeps its fallback (the editor, a new tab) while asked or
// when the host says no.

import { useContext, useState, type ReactNode } from "react";
import { Viewer } from "../images/Viewer";
import { act } from "./act";
import { RefAdderContext, ResOpenContext } from "./adder";
import { useAnswer } from "./resolve";
import type { Cand } from "./scan";
import "../preview/preview.css";

export function RefLink({ cand, host, cwd, children, fallback }: { cand: Cand; host: string; cwd: string; children?: ReactNode; fallback?: ReactNode }) {
  const a = useAnswer(host, cwd, cand);
  const [viewing, setViewing] = useState(false);
  const adder = useContext(RefAdderContext);
  const res = useContext(ResOpenContext);
  if (!a?.ok) return <>{fallback ?? children}</>;
  const ref = a.kind === "app" ? `http://localhost:${a.port}${a.urlPath ?? ""}` : (a.path ?? "");
  const what = a.kind === "app" ? `localhost:${a.port}${a.urlPath ?? ""}` : (a.path ?? "");
  const verb = res && (a.kind === "text" || a.kind === "html") && !adder?.open ? "Open, with its own chat," : a.kind === "image" ? "View" : a.kind === "html" || a.kind === "app" ? "Preview" : a.kind === "text" ? "Edit" : "Show";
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
          else if (a.kind === "text" && adder?.open) adder.open(a.path!);
          else if ((a.kind === "text" || a.kind === "html") && res && a.path) res(a.path); // a tab of its chat, with its own chat
          else act(host, cwd, cand, a);
        }}
      >
        {children}
      </a>
      {adder && ref && <AddRef adder={adder} refPath={ref} />}
      {viewing && <Viewer set={[{ img: { kind: "path", path: a.path! }, host, at: -1 }]} start={0} onClose={() => setViewing(false)} />}
    </>
  );
}

/** "+ artifacts" after a file or link, when its chat's view keeps artifacts; "in artifacts" once it is one. */
export function AddRef({ adder, refPath }: { adder: { add(r: string): void; has(r: string): boolean }; refPath: string }) {
  if (adder.has(refPath)) return <span className="refAdded"> · in artifacts</span>;
  return (
    <button type="button" className="refAdd" title={`Add ${refPath} to this ask's artifacts`} onClick={() => adder.add(refPath)}>
      + artifacts
    </button>
  );
}
