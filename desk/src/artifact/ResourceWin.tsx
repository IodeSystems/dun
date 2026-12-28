// A chat's resource as a tab (docs/product.md "Every resource is a node
// with its own chat, opened as a tab"; Carl 2026-12-24, the resource-tabs
// mockup): the resource on top (a proposal, a question, a file), a version
// line under it (what changed, by whom, when), then its own chat, the
// composer ready with "Ask about <name>…". What is typed there goes to that
// chat, a sub-agent of the main chat for this resource alone (the item
// discussion, plans/Discussion.tsx: `_dun/discuss`), never to the main
// chat. A file no chat has yet is read-only until the first message, which
// starts its chat. The phone's is one screen, the chat's resource tabs a
// strip under the title bar (ResTabs), then two tabs, the resource's name
// and Chat, each the whole height; over the resource one quiet line
// (docs/dun-acp.md "A resource's tab", Carl 2026-12-27).

import { useEffect, useRef, useState } from "react";
import { readFile } from "../editor/open";
import { sessionKey, sessionName, winTitle } from "../hosts";
import { AskAnswerBar } from "../plans/AskAnswerBar";
import { askCopy } from "../plans/askcopy";
import { ItemDiscussion } from "../plans/Discussion";
import { ProposalDoc } from "../plans/ProposalDoc";
import { closedLine } from "../plans/ProposalEdits";
import { askMissing, editChanges, isProposal, picksImages, usePlans, type PlanAsk, type PlanSession } from "../plans/plans";
import { PreviewTile } from "../preview/PreviewTile";
import { ago } from "../recent";
import { status } from "../session";
import * as hostless from "../relay/app";
import * as store from "../store";
import type { Win } from "../store";
import { DocumentPane, type WorkingCopy } from "./DocumentPane";
import { textKind } from "./kind";
import { askName, baseName, fileVersion, newText, saidCount } from "./res";
import "./artifact.css";

type ResWin = Extract<Win, { kind: "artifact" }> & { of: string };

const WHO: Record<string, string> = { agent: "its agent", discussion: "this chat", parent: "the main chat", person: "you" };

/** The version line of an ask: "v3 · revised by this chat · 2 min ago"; a question's "asked 4 min ago". */
export function askVersion(a: PlanAsk, now = Date.now()): string {
  if (a.status) return closedLine(a);
  const at = (t?: string) => {
    const ms = t ? Date.parse(t) : NaN;
    return Number.isFinite(ms) ? ago(ms, now) : "";
  };
  const e = a.edits?.at(-1);
  if (e) {
    const fields = editChanges(e).map((c) => c.field);
    return [`v${a.version ?? e.version}`, (fields.length ? fields.join(", ") + " changed" : "revised") + " by " + (WHO[e.by] ?? e.by), at(e.at)].filter(Boolean).join(" · ");
  }
  if (isProposal(a) || a.kind === "approve") return [`v${a.version ?? 1}`, "proposed by " + WHO.agent, at(a.at)].filter(Boolean).join(" · ");
  return ["asked by " + WHO.agent, at(a.at)].filter(Boolean).join(" · ");
}

/** A file's version line: "v2 · changed by this chat · 2 min ago"; one nobody here wrote, how it came to the chat. */
export function fileVersionLine(v: ReturnType<typeof fileVersion>, made: string | undefined, now = Date.now()): string {
  if (!v.n) return made === "wrote" ? "written for the main chat" : "named in the main chat · read-only until you ask about it";
  return [`v${v.n}`, "changed by " + v.who, v.at ? ago(v.at, now) : ""].filter(Boolean).join(" · ");
}

export function ResourceWin({ win }: { win: ResWin }) {
  const owner = store.useStore((st) => st.sessions[win.of]);
  const hosts = store.useStore((st) => st.hosts);
  const { asks, answered, closed } = usePlans({ hosts });
  const live = win.ask ? [...asks, ...closed, ...answered].find((a) => a.host === win.host && a.id === win.ask) : undefined;
  const last = useRef<PlanAsk | undefined>(live);
  if (live) last.current = live;
  const a = last.current;
  const answeredNow = !!a && !asks.some((x) => x.host === a.host && x.id === a.id);
  const chat = store.useStore((st) => (win.chat ? st.sessions[win.chat] : undefined));
  const said = saidCount(chat);
  // On screen, so what its chat said is read.
  useEffect(() => store.noteResource(win.id, { seen: said }), [win.id, said]);

  const phone = store.useStore((st) => st.phone);
  const [tab, setTab] = useState<"res" | "chat">("res");
  const [n, setN] = useState(0); // the phone's ↻: read the file again
  const name = win.name || (a ? askName(a) : win.path ? baseName(win.path) : "Resource");
  const now = Date.now();
  let top: React.ReactNode;
  let ver = "";
  if (win.path) {
    top = <FileTop host={owner?.workspace ?? win.host} path={win.path} cwd={owner?.cwd ?? ""} id={win.id} n={n} bare={phone} />;
    ver = fileVersionLine(fileVersion(win.path, [{ who: "the main chat", s: owner }, { who: "its chat", s: chat }]), win.made, now);
  } else if (a) {
    top = <AskTop a={a} answered={answeredNow} />;
    ver = askVersion(a, now) + (answeredNow && !a.status ? " · answered" : "");
  } else {
    const why = askMissing(win.host, !!hosts.find((h) => h.name === win.host)?.reachable);
    top = <p className="muted resGone">{why === "gone" ? "This is answered or withdrawn." : why === "unread" ? "It can't be read now: its host is not reachable, or does not list asks." : "Reading it…"}</p>;
  }

  const up = owner && (
    <button type="button" className="linkish resUp" title="Back to the main chat" onClick={() => store.reopenSession(win.of, store.get().phone ? "tab" : "new")}>
      {sessionName(owner)}
    </button>
  );
  if (phone) {
    // Two tabs, the resource first, each the whole height (docs/dun-acp.md "A resource's tab").
    const once = win.path && textKind(win.path) === "html" && hostless.active();
    return (
      <div className="pane resWin resPhone" aria-label={name}>
        <ResTabs of={win.of} cur={win.id} />
        <div className="artTabs" role="tablist" aria-label="The resource or its chat">
          {(["res", "chat"] as const).map((t) => (
            <button key={t} type="button" role="tab" aria-selected={tab === t} className={"artTab" + (tab === t ? " on" : "")} onClick={() => setTab(t)}>
              {t === "res" ? name : "Chat"}
            </button>
          ))}
        </div>
        <div className={"resPane resArt" + (tab === "res" ? "" : " off")} role="tabpanel" aria-label={name} aria-hidden={tab !== "res"}>
          <p className="resLine">
            {up}
            <span className="resLineText">{[name, ver, once ? "loaded once" : ""].filter(Boolean).join(" · ")}</span>
            {win.path && (
              <button
                type="button"
                className="tbtn resReload"
                aria-label="Reload"
                title={once ? "Read it again. Through the relay the host inlines the page's CSS, scripts and images and it loads once; what it fetches later does not load" : "Read it again"}
                onClick={() => setN((x) => x + 1)}
              >
                ↻
              </button>
            )}
          </p>
          <div className="resTop">{top}</div>
        </div>
        <div className={"resPane resChat" + (tab === "chat" ? "" : " off")} role="tabpanel" aria-label="Chat" aria-hidden={tab !== "chat"}>
          <ResChat win={win} a={a} name={name} />
        </div>
      </div>
    );
  }

  return (
    <div className="pane resWin" aria-label={name}>
      <ResTabs of={win.of} cur={win.id} />
      <p className="resHead">
        {up}
        <strong className="resName">{name}</strong>
      </p>
      <div className="resTop">{top}</div>
      {ver && <p className="resVer">{ver}</p>}
      <div className="resChat">
        <ResChat win={win} a={a} name={name} />
      </div>
    </div>
  );
}

/** The resource's own chat: its item discussion on the main chat's session, never the main chat. */
function ResChat({ win, a, name }: { win: ResWin; a?: PlanAsk; name: string }) {
  const owner = store.useStore((st) => st.sessions[win.of]);
  let s: PlanSession | undefined;
  let parent = "";
  let of: store.DiscussOf | undefined;
  if (win.path && owner) {
    s = { agent: owner.agent, sessionId: owner.id, cwd: owner.cwd };
    parent = win.of;
    of = { item: win.path, made: win.made ?? "refers to", underStep: win.step ?? "" };
  } else if (a && !a.live && a.review) {
    s = a;
    of = { review: a.id };
  } else if (a && !a.live && a.step) {
    s = a;
    parent = sessionKey(a.host, a.agent, a.sessionId);
    of = { step: a.step, ask: a.id };
  }
  // The session the request goes through, held.
  useEffect(() => {
    if (parent && s && !store.get().sessions[parent]) store.attachSession(win.host, s.agent, s.sessionId, s.cwd);
  }, [parent]);
  if (!s || !of) return <p className="chatWait muted">{a ? "This one has no chat of its own: answer it above, or ask in the main chat." : "Opening…"}</p>;
  return <ItemDiscussion key={win.id} host={win.host} s={s} parent={parent} of={of} about={name} title={"Chat about " + name} onAgent={(k) => k && store.noteResource(win.id, { chat: k })} />;
}

/** A proposal or a question: its document, and while it waits, its answer (Approve on the right). */
function AskTop({ a, answered }: { a: PlanAsk; answered: boolean }) {
  const [said, setSaid] = useState("");
  const [pick, setPick] = useState<number | undefined>();
  const copy = askCopy(a);
  return (
    <div className="resAsk">
      {!isProposal(a) && <p className="resQ">{a.question}</p>}
      {isProposal(a) ? <ProposalDoc a={a} /> : copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={picksImages(a) ? setPick : undefined} />}
      {said ? (
        <p className="plSaid" role="status">
          Sent: {said}
        </p>
      ) : (
        !answered && !a.status && !a.live && <AskAnswerBar a={a} pick={pick} onSent={setSaid} inTab />
      )}
    </div>
  );
}

/** A file, read-only: an HTML page drawn (the preview), any other its text. */
function FileTop({ host, path, cwd, id, n, bare }: { host: string; path: string; cwd: string; id: string; /** Read again when it changes. */ n: number; /** The preview without its bar (the phone's line has the reload). */ bare: boolean }) {
  const html = textKind(path) === "html";
  const [doc, setDoc] = useState<WorkingCopy | null | undefined>(undefined);
  // Read again as its chat writes it (a new version).
  const writes = store.useStore((st) => Object.values(st.sessions).reduce((n, s) => n + Object.values(s.tools).filter((t) => t.status === "completed" && t.locations.some((l) => l.path === path)).length, 0));
  useEffect(() => {
    if (html) return;
    let live = true;
    readFile(host, path).then(
      (f) => live && setDoc(f.exists ? { kind: textKind(path), name: baseName(path), text: f.content, rev: 0 } : null),
      () => live && setDoc(null),
    );
    return () => void (live = false);
  }, [host, path, writes, n]);
  if (html) return <PreviewTile key={writes + ":" + n} bare={bare} win={{ id: id + ":page", kind: "preview", host, path }} />;
  if (doc === undefined) return <p className="muted">Reading {baseName(path)}…</p>;
  if (doc === null) return <p className="muted">{baseName(path)} cannot be read from here.</p>;
  return <DocumentPane doc={doc} host={host} cwd={cwd} />;
}

/** A resource tab's status: working, waits on you, done; else idle. */
export function resDot(w: Win, st: Pick<store.State, "sessions">, open: PlanAsk[]): string {
  if (w.kind === "tool" && w.job) {
    const s = st.sessions[sessionKey(w.host, w.agent, w.sessionId)];
    const j = s?.jobs?.find((x) => x.id === w.job!.id && x.owner === w.job!.owner);
    return !j ? "idle" : j.state === "running" ? "working" : "done";
  }
  if (w.kind !== "artifact") return "none";
  const c = w.chat ? st.sessions[w.chat] : undefined;
  const cs = c ? status(c) : "";
  if (cs === "working" || cs === "waiting") return cs;
  if (w.ask) return open.some((a) => a.host === w.host && a.id === w.ask && !a.status) ? "waiting" : "done";
  return c ? "done" : "idle";
}

/** A resource tab's "N new": what its chat said since the tab last showed. */
export function resNew(w: Win, st: Pick<store.State, "sessions">): string {
  if (w.kind !== "artifact" || !w.chat) return "";
  return newText(saidCount(st.sessions[w.chat]), w.seen);
}

/** The phone's: the chat's resource tabs as a strip under the title bar, each its dot, its name and "N new". */
export function ResTabs({ of, cur }: { of: string; cur: string }) {
  const phone = store.useStore((st) => st.phone);
  const st = store.useStore((x) => x);
  const { asks } = usePlans({ hosts: st.hosts });
  if (!phone) return null; // the desk's tabs are its tile's
  const wins = store.resourceWins(st, of);
  if (wins.length < 2) return null;
  return (
    <div className="resTabs" role="tablist" aria-label="This chat's open resources">
      {wins.map((w) => {
        const n = resNew(w, st);
        return (
          <button key={w.id} type="button" role="tab" aria-selected={w.id === cur} className={"resTab" + (w.id === cur ? " on" : "")} onClick={() => store.focusWin(w.id)}>
            <span className={"dot " + resDot(w, st, asks)} />
            <span className="tabName">{winTitle(w, st.host, st.sessions)}</span>
            {n && w.id !== cur && <span className="tabNew">{n}</span>}
          </button>
        );
      })}
    </div>
  );
}
