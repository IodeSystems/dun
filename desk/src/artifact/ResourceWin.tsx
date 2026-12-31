// A chat's resource as a tab (docs/product.md "Every resource is a node
// with its own chat, opened as a tab"; Carl 2026-12-24, the resource-tabs
// mockup): the resource on top (a proposal, a question, a file), a version
// line under it (what changed, by whom, when), then its own chat, the
// composer ready with "Ask about <name>…". What is typed there goes to that
// chat, a sub-agent of the main chat for this resource alone (the item
// discussion, plans/Discussion.tsx: `_dun/discuss`), never to the main
// chat. A file no chat has yet is read-only until the first message, which
// starts its chat. On a phone a file draws through the shell (FileRes;
// docs/dun-acp.md "The phone shell", "A resource's tab"): the main chat in
// the bar, Page · Chat, the version line as the content's first line,
// the chat's composer in the foot under both. A proposal or a question,
// on the desk and the phone, is its chat's first entry, in the chat's one
// scroll (Carl 2026-12-28: "all that vertical space is consumed by the
// question as opposed to being an item in the chat, scrollable"); read up
// past it, the line names it and a tap scrolls back. On the phone the
// chat's resource tabs are a strip under the title bar (ResTabs).

import { useEffect, useRef, useState } from "react";
import { useFrame, type Frame, type View } from "../frame/frame";
import { ChatComposer } from "../tiles/ChatComposer";
import { ChatLog } from "../tiles/SessionTile";
import type { Row } from "../tiles/cbar";
import { readFile } from "../editor/open";
import { sessionKey, sessionName, winTitle } from "../hosts";
import { AskAnswerBar } from "../plans/AskAnswerBar";
import { ClosedRecord } from "../plans/AskFullView";
import { useShownCopy } from "../plans/askcopy";
import { ItemDiscussion, toItem, useAway, useItemChat } from "../plans/Discussion";
import { ProposalDoc } from "../plans/ProposalDoc";
import { closedLine } from "../plans/ProposalEdits";
import { askMissing, useAsk, editChanges, isProposal, picksImages, usePlans, type PlanAsk, type PlanSession } from "../plans/plans";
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

/** Now, again each half minute while shown: a version line's "1 min ago" advances. */
export function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000); // a clock on screen, not a wait
    return () => clearInterval(t);
  }, []);
  return now;
}

/** File path's version as written by the main chat (of) and the resource's own chat: its count and its last write, a string that changes only when they do. */
function useFileVersion(path: string, of: string, chat: string | undefined): ReturnType<typeof fileVersion> {
  const k = store.useStore((st) => JSON.stringify(fileVersion(path, [{ who: "the main chat", s: st.sessions[of] }, { who: "its chat", s: chat ? st.sessions[chat] : undefined }])));
  return JSON.parse(k);
}

export function ResourceWin({ win }: { win: ResWin }) {
  const Frame = useFrame();
  // A file through the frame (the phone's shell); anything else as before.
  if (Frame && win.path) return <FileRes win={{ ...win, path: win.path }} Frame={Frame} />;
  return <ResourceTab win={win} />;
}

function ResourceTab({ win }: { win: ResWin }) {
  const owner = store.useStore((st) => st.sessions[win.of]);
  const hosts = store.useStore((st) => st.hosts);
  const { asks, answered, closed } = usePlans({ hosts });
  const found = win.ask ? [...asks, ...closed, ...answered].find((a) => a.host === win.host && a.id === win.ask) : undefined;
  const one = useAsk(win.host, win.ask ?? "", !!found?.trimmed); // a closed ask's document, read by itself
  const live = found?.trimmed && one ? { ...found, docText: one.docText, trimmed: undefined } : found;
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
  const now = useNow();
  const fv = useFileVersion(win.path ?? "", win.of, win.chat);
  const [itemEl, setItemEl] = useState<HTMLElement | null>(null);
  const [folded, setFolded] = useState(false);
  const away = useAway(itemEl);
  let top: React.ReactNode;
  let ver = "";
  if (win.path) {
    top = <FileTop host={owner?.workspace ?? win.host} path={win.path} cwd={owner?.cwd ?? ""} id={win.id} rev={fv.n + ":" + n} bare={phone} />;
    ver = fileVersionLine(fv, win.made, now);
  } else if (a) {
    top = <AskTop a={a} answered={answeredNow} />;
    ver = askVersion(a, now) + (answeredNow && !a.status ? " · answered" : "");
  } else {
    const why = askMissing(win.host, !!hosts.find((h) => h.name === win.host)?.reachable);
    top = <p className="muted resGone">{why === "gone" ? "This is answered or withdrawn." : why === "unread" ? "It can't be read now: its host is not reachable, or does not list asks." : why === "slow" ? "Its host is slow to answer; this is not in what it last said." : "Reading it…"}</p>;
  }

  const up = owner && (
    <button type="button" className="linkish resUp" title="Back to the main chat" onClick={() => store.reopenSession(win.of, store.get().phone ? "tab" : "new")}>
      {sessionName(owner)}
    </button>
  );
  if (!win.path) {
    // A proposal or a question: the first entry of its chat, in the chat's one scroll (docs/dun-acp.md "A resource's tab").
    // The Full Ask View (docs/asks.md "Where an ask renders", increment b): the card, the conversation's first entry, folds to its version line.
    const item = (
      <div className={"resItem" + (folded ? " folded" : "")} ref={setItemEl}>
        {!folded && top}
        {ver && <p className="resVer">{ver}</p>}
      </div>
    );
    const open = !!a && !answeredNow && !a.status;
    // Its state, in the head over the conversation: whom it waits on, or how it ended.
    const state = !a ? "" : open ? "waiting on " + (a.to ? a.toName || a.to : "you") : a.status ? closedLine(a) || a.status : "answered";
    return (
      <div className={"pane resWin" + (phone ? " resPhone" : "")} aria-label={name}>
        <ResTabs of={win.of} cur={win.id} />
        <p className="resHead">
          {up}
          {(away || folded) && itemEl ? (
            <button
              type="button"
              className="linkish resName resBack"
              onClick={() => {
                setFolded(false);
                toItem(itemEl, "smooth");
              }}
              title="Back to it"
            >
              {name}
              {open ? " · Answer" : ""}
            </button>
          ) : (
            <strong className="resName">{name}</strong>
          )}
          {state && <span className={"resState" + (open ? " wait" : "")}>{state}</span>}
          {a && (
            <button type="button" className="linkish resFold" aria-expanded={!folded} onClick={() => setFolded((f) => !f)} title={folded ? "Show the card" : "Fold the card to its line"}>
              {folded ? "Show" : "Fold"}
            </button>
          )}
        </p>
        <div className="resChat">
          <ResChat win={win} a={a} name={name} head={item} />
        </div>
      </div>
    );
  }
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

  // An HTML file is its page, the window's main content: the page fills the free height over its chat (fillPage, artifact.css).
  return (
    <div className={"pane resWin" + (textKind(win.path) === "html" ? " fillPage" : "")} aria-label={name}>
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

/**
 * A file and its own chat through the frame (the phone's shell;
 * docs/dun-acp.md "A resource's tab"): the main chat in the bar (up),
 * Page · Chat, the version line the content's first line on both, the
 * path, Reload and the relay's note in Info, the main chat's panel at the
 * far right (its Resources switch between its resources: no strip), and
 * the chat's composer in the foot under both views, one draft. Before the
 * chat exists the composer's first send starts it.
 */
function FileRes({ win, Frame }: { win: ResWin & { path: string }; Frame: Frame }) {
  const name = win.name || baseName(win.path);
  const held = store.useStore((st) => !!st.sessions[win.of]);
  if (!held) return <Frame title={name}><p className="shNote muted">Opening…</p></Frame>;
  return <FileResIn win={win} name={name} Frame={Frame} />;
}

function FileResIn({ win, name, Frame }: { win: ResWin & { path: string }; name: string; Frame: Frame }) {
  // The main chat's parts this draws, each its own answer: its streaming does not draw the file again.
  const ownerName = store.useStore((st) => (st.sessions[win.of] ? sessionName(st.sessions[win.of]!) : ""));
  const ownerDot = store.useStore((st) => (st.sessions[win.of] ? status(st.sessions[win.of]!) : "none"));
  const where = store.useStore((st) => {
    const o = st.sessions[win.of];
    return JSON.stringify({ host: o?.workspace ?? win.host, cwd: o?.cwd ?? "", agent: o?.agent ?? "", id: o?.id ?? "" });
  });
  const o = JSON.parse(where) as { host: string; cwd: string; agent: string; id: string };
  const said = store.useStore((st) => saidCount(win.chat ? st.sessions[win.chat] : undefined));
  const [view, setView] = useState("page");
  // The chat is read while Chat is shown; on Page its tab says what came
  // since. Opened on Page, what it had said is read: "1 new" counts from here.
  useEffect(() => {
    if (view === "chat" || win.seen === undefined) store.noteResource(win.id, { seen: said });
  }, [win.id, win.seen, said, view]);
  const [n, setN] = useState(0); // Info's Reload
  const now = useNow();
  const fv = useFileVersion(win.path, win.of, win.chat);
  const ver = fileVersionLine(fv, win.made, now);
  const html = textKind(win.path) === "html";
  const once = html && hostless.active();
  const of = { item: win.path, made: win.made ?? "refers to", underStep: win.step ?? "" };
  const chat = useItemChat(win.host, { agent: o.agent, sessionId: o.id, cwd: o.cwd }, win.of, of, (k) => k && store.noteResource(win.id, { chat: k }));
  const childHeld = store.useStore((st) => !!chat.child && !!st.sessions[chat.child]);
  const pendingKey = chat.pkey;
  const pending = { host: win.host, agent: chat.owner.agent, cwd: chat.owner.cwd, onSend: (v: string) => void chat.start(v) };
  const meta = <p className="shMeta">{ver}</p>;
  const head = (
    <>
      {meta}
      {chat.err && (
        <p className="plSaid discErr" role="status">
          <span>{chat.err}</span>
          {chat.waiting && (
            <button type="button" className="docLink" disabled={chat.busy} onClick={() => void chat.start()} title="Start the chat again; what you sent goes to it">
              Retry
            </button>
          )}
        </p>
      )}
    </>
  );
  const info: Row[] = [
    { kind: "info", label: "", node: <span className="pAboutLine mono">{win.path}</span> },
    { kind: "action", label: "Reload", hint: "Read it again", onSelect: () => setN((x) => x + 1) },
    ...(once ? [{ kind: "info" as const, label: "", node: <span className="pAboutLine">A snapshot through the relay: what it fetches later does not load.</span> }] : []),
  ];
  const views: View[] = [
    {
      id: "page",
      label: html ? "Page" : "File",
      body: (
        <div className="shScroll">
          {meta}
          {html ? <FileTop host={o.host} path={win.path} cwd={o.cwd} id={win.id} rev={fv.n + ":" + n} bare /> : <div className="shDoc"><FileTop host={o.host} path={win.path} cwd={o.cwd} id={win.id} rev={fv.n + ":" + n} bare /></div>}
        </div>
      ),
    },
    {
      id: "chat",
      label: "Chat",
      note: view === "chat" ? undefined : newText(said, win.seen) || undefined,
      body:
        chat.n === null ? (
          <p className="shNote muted resNoChat">This chat's agent cannot hold a chat about {name}. Ask about it in the main chat.</p>
        ) : chat.child && childHeld && !chat.waiting ? (
          <ChatLog skey={chat.child} discussion head={head} />
        ) : chat.child && !chat.waiting ? (
          <p className="shNote muted">Opening the discussion…</p>
        ) : (
          <ChatLog skey={pendingKey} discussion head={head} pending={pending} />
        ),
    },
  ];
  const foot = chat.n === null ? undefined : chat.child && !chat.waiting ? childHeld ? <ChatComposer skey={chat.child} discussion about={name} /> : undefined : <ChatComposer skey={pendingKey} discussion about={name} pending={pending} />;
  return (
    <Frame
      title={name}
      parent={{ name: ownerName, dot: ownerDot, up: () => store.reopenSession(win.of, "tab") }}
      panel={win.of}
      info={info}
      views={views}
      onView={setView}
      foot={foot}
    />
  );
}

/** The resource's own chat: its item discussion on the main chat's session, never the main chat. */
function ResChat({ win, a, name, head }: { win: ResWin; a?: PlanAsk; name: string; /** The item, its chat's first entry (a proposal's, a question's). */ head?: React.ReactNode }) {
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
  if (!s || !of) {
    const why = <p className="chatWait muted">{a ? (head ? "This one has no chat of its own: answer it here, or ask in the main chat." : "This one has no chat of its own: answer it above, or ask in the main chat.") : "Opening…"}</p>;
    return head ? (
      <div className="discAlone">
        {head}
        {why}
      </div>
    ) : (
      why
    );
  }
  return <ItemDiscussion key={win.id} host={win.host} s={s} parent={parent} of={of} about={name} title={"Chat about " + name} head={head} onAgent={(k) => k && store.noteResource(win.id, { chat: k })} />;
}

/** A proposal or a question: its document, and while it waits, its answer (Approve on the right). */
function AskTop({ a, answered }: { a: PlanAsk; answered: boolean }) {
  const [said, setSaid] = useState("");
  const [pick, setPick] = useState<number | undefined>();
  const { copy, unread, read } = useShownCopy(a);
  return (
    <div className="resAsk">
      {!isProposal(a) && <p className="resQ">{a.question}</p>}
      {isProposal(a) ? <ProposalDoc a={a} /> : copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={picksImages(a) ? setPick : undefined} onRead={read} />}
      {a.status ? (
        <ClosedRecord a={a} /> // the host's record, once it has one: it replaces what was sent from here
      ) : said ? (
        <p className="plSaid" role="status">
          Sent: {said}
        </p>
      ) : (
        !answered && !a.live && <AskAnswerBar a={a} pick={pick} onSent={setSaid} inTab unread={unread} />
      )}
    </div>
  );
}

/** A file, read-only: an HTML page drawn (the preview), any other its text. */
function FileTop({ host, path, cwd, id, rev, bare }: { host: string; path: string; cwd: string; id: string; /** Read again when it changes: a new version written (its main chat's or its own chat's write), a reload asked. */ rev: string; /** The preview without its bar (the phone's line has the reload). */ bare: boolean }) {
  const html = textKind(path) === "html";
  const [doc, setDoc] = useState<WorkingCopy | null | undefined>(undefined);
  useEffect(() => {
    if (html) return;
    let live = true;
    readFile(host, path).then(
      (f) => live && setDoc(f.exists ? { kind: textKind(path), name: baseName(path), text: f.content, rev: 0 } : null),
      () => live && setDoc(null),
    );
    return () => void (live = false);
  }, [host, path, rev]);
  if (html) return <PreviewTile rev={rev} bare={bare} win={{ id: id + ":page", kind: "preview", host, path }} />;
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

/** The phone's old screen's (a proposal's, a question's): the chat's resource tabs as a strip under the title bar, each its dot, its name and "N new". */
export function ResTabs({ of, cur }: { of: string; cur: string }) {
  const phone = store.useStore((st) => st.phone);
  const hosts = store.useStore((st) => st.hosts);
  const { asks } = usePlans({ hosts });
  // What the strip shows, as one string: the strip draws again only when a tab's dot, name or "N new" changes.
  const k = store.useStore((st) => (phone ? JSON.stringify(store.resourceWins(st, of).map((w) => ({ id: w.id, dot: resDot(w, st, asks), name: winTitle(w, st.host, st.sessions), n: resNew(w, st) }))) : "[]"));
  const tabs = JSON.parse(k) as { id: string; dot: string; name: string; n: string }[];
  if (!phone) return null; // the desk's tabs are its tile's
  if (tabs.length < 2) return null;
  return (
    <div className="resTabs" role="tablist" aria-label="This chat's open resources">
      {tabs.map((w) => (
        <button key={w.id} type="button" role="tab" aria-selected={w.id === cur} className={"resTab" + (w.id === cur ? " on" : "")} onClick={() => store.focusWin(w.id)}>
          <span className={"dot " + w.dot} />
          <span className="tabName">{w.name}</span>
          {w.n && w.id !== cur && <span className="tabNew">{w.n}</span>}
        </button>
      ))}
    </div>
  );
}
