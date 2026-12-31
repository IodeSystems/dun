// An ask's artifact in a window of its own (store.openArtifact; Carl
// 2026-12-17: "the artifact is very large, I wouldn't mind opening it in
// another tab/window on desktop"): the artifact alone, large, while its
// discussion stays where it was. The ask's head says what it belongs to;
// answering stays on the ask. Its tile's pop-out takes it to a browser
// window of its own. After the ask is answered it keeps the last text read.

import { useRef } from "react";
import type { Win } from "../store";
import * as store from "../store";
import { artifactCopy, askHead } from "../plans/askcopy";
import { askMissing, usePlans, type PlanAsk } from "../plans/plans";
import { DocumentPane } from "./DocumentPane";
import { ResourceWin } from "./ResourceWin";

export function ArtifactWin({ win }: { win: Extract<Win, { kind: "artifact" }> }) {
  // A chat's resource: the resource and its own chat (ResourceWin.tsx).
  if (win.of) return <ResourceWin win={{ ...win, of: win.of }} />;
  return <AskArtifact win={win} />;
}

function AskArtifact({ win }: { win: Extract<Win, { kind: "artifact" }> }) {
  const hosts = store.useStore((s) => s.hosts);
  const { asks } = usePlans({ hosts });
  const live = asks.find((a) => a.host === win.host && a.id === win.ask);
  const last = useRef<PlanAsk | undefined>(live);
  if (live) last.current = live;
  const a = last.current;
  const copy = a ? artifactCopy(a, win.n) : undefined;
  if (!a || !copy)
    return <div className="pane muted">{{ gone: "This ask is answered or withdrawn.", unread: "This ask can't be read now: its host is not reachable, or does not list asks.", reading: "Reading the ask…", slow: "Its host is slow to answer; this ask is not in what it last said." }[askMissing(win.host, !!hosts.find((h) => h.name === win.host)?.reachable)]}</div>;
  return (
    // An HTML artifact is the window's main content: its page fills the free height (fillPage, artifact.css).
    <div className={"pane artWin" + (copy.kind === "html" ? " fillPage" : "")} aria-label={win.name || "Artifact"}>
      <p className="plAskHead">
        {askHead(a)}
        {!live && " · answered"}
      </p>
      <DocumentPane doc={copy} host={a.host} cwd={a.cwd} />
    </div>
  );
}
