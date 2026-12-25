// One ask, open (docs/asks.md "The Asks view"; chat first, Carl
// 2026-12-22: "let's go back to what WORKS. chat with a context"). The
// main pane is the ask's own chat (AsksView); beside it the panel
// (AskPanel): its plan, a line a step, and its artifacts, a line each,
// each with Discuss and Open. Open shows the item in the main pane in
// place of the chat (FocusPane: an ask's card parts, ProposalDoc,
// DocumentPane, AskAnswerBar with Approve on the right; a step; a file or
// link), Discuss its discussion (DiscussMain: the item's sub-agent's
// chat, the standard one), each under "‹ <ask>" back to the chat.

import { Fragment, useEffect, useRef, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { DocumentPane, type WorkingCopy } from "../artifact/DocumentPane";
import { readFile } from "../editor/open";
import { tilde } from "../hosts";
import { Markdown } from "../markdown/Markdown";
import { AskAnswerBar } from "../plans/AskAnswerBar";
import { AskCard } from "../plans/AskCard";
import { askCopy } from "../plans/askcopy";
import { ItemDiscussion } from "../plans/Discussion";
import { ProposalDoc } from "../plans/ProposalDoc";
import { closedLine } from "../plans/ProposalEdits";
import { MARK_GLYPH, isProposal, picksImages, type PlanAsk, type PlanSession } from "../plans/plans";
import * as store from "../store";
import { AskItemView } from "../yourasks/AskItemView";
import { BoxTime } from "./box";
import { useComposerFocus } from "./focus";
import { go, noteDiscussion, textOf, useDiscussions } from "./data";
import { addedItem, artifactsOf, childName, focusOf, fromText, shortPath, waitWords, type Ask, type Item, type StepView } from "./model";

export const itemFocus = (it: Item) => (it.kind === "ask" && it.ask ? "ask:" + it.ask.id : "item:" + it.key);

/** An item's state in plain words: a helper's plan progress ("0/1") is working. */
function statusWord(it: Item): string {
  const s = it.status;
  if (!s) return "";
  if (it.kind === "ask") return "needs you";
  if (it.kind === "linked" && s === "waiting") return ""; // "Waits for:" says it
  if (s === "running" || s === "busy" || /^\d+\/\d+$/.test(s)) return "working";
  return s;
}

/** An item's words in the plan: what it is, then its title. */
function itemWords(it: Item, a: Ask): string {
  switch (it.kind) {
    case "agent":
    case "owner":
      if (it.key.startsWith("child:")) return it.title; // a Started here chat (childrenOf): no step's helper, its own title
      if (it.folder && it.node) return childName(it) + ": " + it.title; // the stream on its step (phase d): named by its folder, as its tab and its line are
      return "Done by a helper"; // its folder and state follow (round 1: "handed to · … · 0/1" was jargon)
    case "linked":
      return "Waits for: " + it.title;
    case "ask":
      if (it.ask?.status) return closedLine(it.ask);
      return it.ask && isProposal(it.ask) ? `${it.ask.artifacts.length} to review` : "a question for you";
    case "report":
      return "report";
    case "url":
      return it.title;
    case "file":
      return tilde(shortPath(it.ref ?? it.title, a.root.cwd), store.homeOf(a.host));
  }
}

export const skeyOf = (n: { host: string; open: { agent: string; sessionId: string } }) => n.host + "/" + n.open.agent + "/" + n.open.sessionId;

/** The session key of a node, holding it (loaded, after the render) so a discussion can go through it. */
function useHeld(n: Ask["root"] | undefined): string {
  const k = n ? skeyOf(n) : "";
  useEffect(() => {
    if (n && !store.get().sessions[k]) store.attachSession(n.host, n.open.agent, n.open.sessionId, n.open.cwd);
  }, [k]);
  return k;
}

/** The item in focus, open. beside: the plan column shows beside it (the laptop's), so a done ask's focus need not list its steps again. */
/** The chat an "item:" focus opens, when it is one (a stream the ask started, a helper's session): what the laptop opens as a tab beside the ask's chat (AsksView ChatTabs). */
export function chatItemOf(a: Ask, focus: string): Item | undefined {
  if (!focus.startsWith("item:")) return undefined;
  const k = focus.slice(5);
  const it = [...(a.children ?? []), ...a.steps.flatMap((s) => s.items)].find((i) => i.key === k);
  return it?.route === "chat" && it.node ? it : undefined;
}

export function FocusPane({ a, focus, beside }: { a: Ask; focus: string; beside?: boolean }) {
  const f = focus || focusOf(a) || "";
  if (f.startsWith("ask:")) {
    const ask = a.needs.find((n) => n.kind === "ask" && n.ask.id === f.slice(4));
    const it = a.steps.flatMap((s) => s.items).find((i) => i.ask?.id === f.slice(4));
    const x = ask?.kind === "ask" ? ask.ask : it?.ask;
    if (x) return <AskFocus key={x.id} a={a} x={x} />;
  }
  if (f.startsWith("yours:")) return <AskItemView host={a.host} id={f.slice(6)} />;
  if (f.startsWith("step:")) {
    const s = a.steps.find((x) => x.step.id === f.slice(5));
    if (s) return <StepFocus key={s.step.id} a={a} s={s} />;
  }
  if (f.startsWith("item:")) {
    const k = f.slice(5);
    // A file the chat named, opened from it (refs/adder.ts open): an item of its own, an artifact or not.
    const it = [...a.items, ...(a.children ?? []), ...a.steps.flatMap((s) => s.items)].find((i) => i.key === k) ?? (k.startsWith("ref:") ? addedItem(a.root, k.slice(4)) : undefined);
    if (it) return <ItemFocus key={it.key} a={a} it={it} />;
  }
  return <Overview a={a} beside={beside} />;
}

/** A closed step's outcome in a word: done, withdrawn (its proposal taken back), dropped. */
export function outcomeOf(s: StepView): string {
  if (s.mark === "done") return "done";
  if (s.mark !== "dropped") return "";
  return s.items.some((i) => i.kind === "ask" && i.ask?.status === "withdrawn") ? "withdrawn" : "dropped";
}

/** Nothing waits on the person: where it stands. A finished ask leads with what it did: with the plan beside it, its last words and the files it made; without (the phone's), its steps too, each with its outcome and its files. Each openable. */
function Overview({ a, beside }: { a: Ask; beside?: boolean }) {
  const done = a.state === "done";
  const open = (f: string) => go({ open: f, discuss: "" });
  const made = (its: Item[]) => its.filter((i) => i.kind === "file" || i.kind === "report" || i.kind === "url" || i.kind === "ask"); // what it made and decided; its helpers are How it went's
  const files = [...a.items, ...a.steps.flatMap((s) => s.items)].filter((i, n, all) => (i.kind === "file" || i.kind === "report" || i.kind === "url") && all.findIndex((j) => j.key === i.key) === n);
  const item = (it: Item) => (
    <li key={it.key}>
      <button type="button" className="asksItem" onClick={() => open(itemFocus(it))}>
        {itemWords(it, a)}
        {it.made && <span className="asksQuiet"> · {it.made}</span>}
      </button>
    </li>
  );
  return (
    <div className="asksFocus">
      <p className="asksLabel">{done ? "Done" : a.state === "planning" ? "Planning" : "Working"}</p>
      <h2 className="asksFocusTitle">{a.title}</h2>
      {a.signal && <p className="asksSignal">{a.signal}</p>}
      {done && beside && files.length > 0 && <ul className="asksItems asksOutputs">{files.map(item)}</ul>}
      {done && !beside && made(a.items).length > 0 && <ul className="asksItems asksOutputs">{made(a.items).map(item)}</ul>}
      {done && !beside && a.steps.length > 0 && (
        <ol className="asksSteps" aria-label="What it did">
          {a.steps.map((s) => (
            <li key={s.step.id} className={"asksStep " + s.mark}>
              <button type="button" className="asksStepHead" onClick={() => open("step:" + s.step.id)}>
                <span className="asksMark" aria-hidden>
                  {MARK_GLYPH[s.mark]}
                </span>
                <span className="asksStepTitle">
                  {s.step.title}
                  {outcomeOf(s) && <span className="asksQuiet"> · {outcomeOf(s)}</span>}
                </span>
              </button>
              {made(s.items).length > 0 && <ul className="asksItems asksOutputs">{made(s.items).map(item)}</ul>}
            </li>
          ))}
        </ol>
      )}
      <p className="asksQuiet">{done ? "Nothing needs you here." : "Nothing needs you here. Pick a step or an item to open it."}</p>
    </div>
  );
}

/** An ask (a proposal, a question, a live request): its itemized head, its content and its answer, and its discussion. */
function AskFocus({ a, x }: { a: Ask; x: PlanAsk }) {
  const [said, setSaid] = useState("");
  const [pick, setPick] = useState<number | undefined>();
  const copy = askCopy(x);
  const step = a.steps.find((s) => s.step.id === x.step);
  const n = x.artifacts?.length ?? 0;
  const head = step ? `Step ${x.step}${n > 1 ? ` · ${n} to review` : ""}` : x.step ? "Step " + x.step : "";
  const discuss = () => go({ discuss: "ask:" + x.id, open: "" });
  return (
    <div className="asksFocus">
      {head && <p className="asksLabel">{head}</p>}
      <h2 className="asksFocusTitle">{step?.step.title || x.stepTitle || x.question}</h2>
      {/* a proposal leads with its own What / On approve / Why (ProposalDoc) */}
      {!isProposal(x) && <dl className="asksHead">
        <dt>What</dt>
        <dd>{x.question}</dd>
        {x.use && (
          <>
            <dt>On approve</dt>
            <dd>{x.use}</dd>
          </>
        )}
        {(x.brief?.tldr || x.why) && (
          <>
            <dt>Why</dt>
            <dd>{x.brief?.tldr || x.why}</dd>
          </>
        )}
      </dl>}
      {x.status ? (
        <>
          {/* taken back: what it was, its edits, its discussion; nothing to answer */}
          <p className="asksQuiet" role="status">
            {closedLine(x)}
          </p>
          {isProposal(x) && <ProposalDoc a={x} />}
          <DiscussLink a={a} f={"ask:" + x.id} />
        </>
      ) : x.live ? (
        <AskCard a={x} bare />
      ) : said ? (
        <p className="plSaid" role="status">
          Sent: {said}
        </p>
      ) : (
        <>
          {isProposal(x) ? <ProposalDoc a={x} /> : copy && <DocumentPane doc={copy} host={x.host} cwd={x.cwd} selected={pick} onSelect={picksImages(x) ? setPick : undefined} />}
          <AskAnswerBar
            a={x}
            pick={pick}
            onSent={setSaid} // the rail's counts and the list move with the host's model (the answer is pending in it at once)
            onDiscuss={discuss}
            sendBack
          />
        </>
      )}
    </div>
  );
}

/** A step: its state, what it is done when, its body, who runs it, its items; its discussion when it has items. */
function StepFocus({ a, s }: { a: Ask; s: StepView }) {
  const home = store.homeOf(a.host);
  return (
    <div className="asksFocus">
      <p className="asksLabel">
        Step {s.step.id}
        {s.after && " · " + s.after}
      </p>
      <h2 className="asksFocusTitle">{s.step.title}</h2>
      <dl className="asksHead">
        <dt>State</dt>
        <dd>{s.step.status === "doing" ? "working" : s.step.status === "todo" ? "not started" : s.step.status}</dd>
        <dt>Who</dt>
        <dd>
          {s.runner.label === "root" ? "the ask's own agent" : "a helper"}
          {s.runner.folder && " in " + tilde(s.runner.folder, home)}
        </dd>
        {s.step.doneWhen && (
          <>
            <dt>Done when</dt>
            <dd>{s.step.doneWhen}</dd>
          </>
        )}
      </dl>
      {s.step.body && <Markdown text={s.step.body} cwd={a.root.cwd} host={a.host} />}
      <DiscussLink a={a} f={"step:" + s.step.id} />
    </div>
  );
}

/** A file's text as the document pane shows it. */
function useFileCopy(host: string, path: string | undefined): WorkingCopy | undefined | null {
  const [doc, setDoc] = useState<WorkingCopy | undefined | null>(undefined);
  useEffect(() => {
    if (!path || path.includes("://")) return setDoc(null);
    let live = true;
    readFile(host, path).then(
      (f) => live && setDoc(f.exists ? { kind: /\.(md|markdown)$/i.test(path) ? "markdown" : "text", name: path.slice(path.lastIndexOf("/") + 1), text: f.content, rev: 0 } : null),
      () => live && setDoc(null),
    );
    return () => void (live = false);
  }, [host, path]);
  return doc;
}

/** An item: a session (its own chat), a file or link (its text and its discussion), a linked plan (its step's discussion, the item quoted). */
function ItemFocus({ a, it }: { a: Ask; it: Item }) {
  const home = store.homeOf(a.host);
  const doc = useFileCopy(a.host, it.kind === "file" || it.kind === "report" ? it.ref : undefined);
  const chatKey = useHeld(it.route === "chat" ? it.node : undefined);
  const head = (
    <>
      <p className="asksLabel">{fromText(a, it)}</p>
      <h2 className="asksFocusTitle">{itemWords(it, a)}</h2>
      {(it.made || it.folder || it.status) && (
        <p className="asksQuiet">{[it.made, statusWord(it), it.folder ? "in " + tilde(it.folder, home) : ""].filter(Boolean).join(" · ")}</p>
      )}
    </>
  );
  if (it.route === "chat" && it.node) {
    return (
      <div className="asksFocus">
        {head}
        <ChatPane skey={chatKey} waiting="Opening its chat…" />
      </div>
    );
  }
  const owner = it.owner;
  return (
    <div className="asksFocus">
      {head}
      {it.kind === "url" && it.ref && (
        <p>
          <a href={it.ref} target="_blank" rel="noreferrer">
            {it.ref}
          </a>
        </p>
      )}
      {doc && <DocumentPane doc={doc} host={a.host} cwd={owner.cwd} />}
      {doc === null && it.kind !== "url" && it.kind !== "linked" && <p className="asksQuiet">This file cannot be read from here.</p>}
      <DiscussLink a={a} f={"item:" + it.key} />
    </div>
  );
}

// ---- an item's discussion: a lazy sub-agent session of its owner, opened
// in the standard chat (Carl 2026-12-21: "we should use the standard chat
// interface for starting the discussion"), in the main pane.

interface Target {
  /** What it is of, for the owner's discuss request; none: the owner's own chat is the discussion. */
  of?: store.DiscussOf;
  /** The owner: its session (a review's is the gateway's, by the item). */
  s: PlanSession;
  node?: Ask["root"];
  /** The composer's first words, when the discussion is the step's: the item quoted. */
  prefill?: string;
  /** What it is about, for the chat's head. */
  about: string;
  /** The file it is about, when it is one: a new version of it is said in the chat's head. */
  ref?: string;
}

/** The discussion of the item in focus f, or undefined when it has none (a session: its chat is the item). */
export function discussTarget(a: Ask, f: string): Target | undefined {
  if (f.startsWith("ask:")) {
    const ask = a.needs.find((n) => n.kind === "ask" && n.ask.id === f.slice(4));
    const x = ask?.kind === "ask" ? ask.ask : a.steps.flatMap((s) => s.items).find((i) => i.ask?.id === f.slice(4))?.ask;
    if (!x || x.live) return undefined;
    const about = x.artifacts?.length === 1 ? x.artifacts[0].name || x.artifacts[0].label : x.stepTitle || x.question;
    if (x.review) return { of: { review: x.id }, s: x, about };
    const owner = a.tree.find((t) => t.id === x.session || t.open.sessionId === x.sessionId) ?? a.root;
    return { of: x.step ? { step: x.step, ask: x.id } : undefined, s: owner.open, node: owner, about };
  }
  if (f.startsWith("step:")) {
    const s = a.steps.find((x) => x.step.id === f.slice(5));
    if (!s) return undefined;
    return { of: s.items.length ? { step: s.step.id, ask: "" } : undefined, s: a.root.open, node: a.root, about: "step " + s.step.id };
  }
  if (f.startsWith("item:")) {
    const k = f.slice(5);
    const it = [...a.items, ...a.steps.flatMap((s) => s.items)].find((i) => i.key === k) ?? (k.startsWith("ref:") ? addedItem(a.root, k.slice(4)) : undefined);
    if (!it || it.route === "chat" || it.route === "own") return undefined;
    const name = it.ref ? it.ref.slice(it.ref.lastIndexOf("/") + 1) || it.ref : it.title;
    if (it.route === "item" && it.ref) return { of: { item: it.ref, made: it.made ?? "refers to", underStep: it.step }, s: it.owner.open, node: it.owner, about: name, ref: it.ref };
    if (it.step) return { of: { step: it.step, ask: "" }, s: a.root.open, node: a.root, prefill: it.ref ? `About ${it.ref}: ` : `About "${it.title}": `, about: name };
    return { s: a.root.open, node: a.root, about: name };
  }
  return undefined;
}

/**
 * What waits on the person, over the ask's chat: the one proposal or
 * question it holds, with its answer bar (Approve on the right). The trial
 * approve-proposal: the chat said "Approve it and I post it" and showed no
 * Approve; only the panel's Review led to one.
 */
export function NeedsBar({ a }: { a: Ask }) {
  const [said, setSaid] = useState("");
  const asks = a.needs.flatMap((n) => (n.kind === "ask" && !n.ask.live ? [n.ask] : []));
  if (asks.length !== 1) return null; // none, or several: the panel's Needs you lists them
  const x = asks[0];
  const f = "ask:" + x.id;
  return (
    <section className="asksNeedsBar" aria-label="Needs you">
      <p className="asksNeedsWhat">
        <span className="asksNeeds">Needs you</span> · {needWords(x)}
        {" · "}
        <button type="button" className="asksLink" onClick={() => go({ open: f, discuss: "" })}>
          Review
        </button>
      </p>
      {said ? (
        <p className="plSaid" role="status">
          Sent: {said}
        </p>
      ) : (
        <AskAnswerBar
          a={x}
          onSent={setSaid}
          onDiscuss={() => go({ discuss: f, open: "" })}
          sendBack
        />
      )}
    </section>
  );
}

/** A pending ask's words: its step's title, "Proposal: " before a proposal's when the title does not say it. */
function needWords(x: PlanAsk): string {
  const t = x.stepTitle || x.question;
  return isProposal(x) && !/^proposal\b/i.test(t) ? "Proposal: " + t : t;
}

/** "Discuss this", on the right under an item opened in the main pane. */
function DiscussLink({ a, f }: { a: Ask; f: string }) {
  if (!discussTarget(a, f)) return null;
  return (
    <p className="asksDiscussLink">
      <button type="button" className="asksLink" onClick={() => go({ discuss: f, open: "" })}>
        Discuss this
      </button>
    </p>
  );
}

/** Item f's discussion, the main pane's: its sub-agent's chat (ChatPane, the session window's), what it is about over it. */
export function DiscussMain({ a, f }: { a: Ask; f: string }) {
  const t = discussTarget(a, f);
  const parent = useHeld(t?.node);
  const child = useDiscussions()[f];
  const box = useRef<HTMLDivElement>(null);
  useComposerFocus(box, f + "\n" + (child ?? ""));
  // Its discussion wrote the file: a new version, one tap from its preview.
  const revised = store.useStore((st) => {
    const x = child && t?.ref ? st.sessions[child] : undefined;
    return !!x && textOf(x).wrote.some((p) => p === t!.ref || p.endsWith("/" + t!.ref));
  });
  if (!t) return <p className="asksQuiet">This has no discussion of its own: the ask's chat is where to talk about it.</p>;
  return (
    <div className="asksChat" aria-label="Discussion" ref={box}>
      <p className="asksSubHead">
        <span className="asksQuiet">Discussing </span>
        <span>{t.about}</span>
        <span className="grow" />
        {revised && (
          <button type="button" className="asksLink" onClick={() => go({ open: f, discuss: "" })}>
            new version · open ›
          </button>
        )}
      </p>
      {t.of ? (
        <ItemDiscussion key={f} chat host={a.host} s={t.s} parent={"review" in t.of ? "" : parent} of={t.of} prefill={t.prefill} title="" onAgent={(k) => noteDiscussion(f, k)} />
      ) : (
        <ChatPane skey={parent} waiting="Opening its chat…" />
      )}
    </div>
  );
}

/** The ask's panel: what needs the person, its plan (a line a step) and its artifacts (a line each), each with Discuss and Open on the right. */
export function AskPanel({ a, onPick }: { a: Ask; /** After a pick: the phone's sheet closes. */ onPick?: () => void }) {
  const home = store.homeOf(a.host);
  const arts = artifactsOf(a);
  const pick = (r: { open?: string; discuss?: string }) => {
    go({ open: r.open ?? "", discuss: r.discuss ?? "" });
    onPick?.();
  };
  // Each button's name says what it is of ("Discuss friday-summary.md"): the line's words are its label.
  const acts = (f: string, what: string, openLabel = "Open") => (
    <span className="asksActs">
      {discussTarget(a, f) && (
        <button type="button" className="asksLink" aria-label={"Discuss " + what} onClick={() => pick({ discuss: f })}>
          Discuss
        </button>
      )}
      <button type="button" className="asksLink" aria-label={openLabel + " " + what} onClick={() => pick({ open: f })}>
        {openLabel}
      </button>
    </span>
  );
  const others = a.needs.filter((n) => n.kind !== "ask");
  const wait = waitOf(a);
  return (
    <div className="asksPanelBody">
      {wait && (
        <section aria-label="Waiting on">
          <ul className="asksLines">
            <li className="asksLine">
              <span className="asksLineText">
                Waiting on {wait.words}
                {wait.it && statusWord(wait.it) && <span className="asksQuiet"> · {statusWord(wait.it)}</span>}
              </span>
              {wait.it && acts(itemFocus(wait.it), wait.name)}
            </li>
          </ul>
        </section>
      )}
      {others.length > 0 && (
        <section aria-label="Needs you">
          <p className="asksLabel">Needs you</p>
          <ul className="asksLines">
            {others.map((n) => {
              const f = n.kind === "step" ? "step:" + n.step.id : n.kind === "yours" ? "yours:" + n.it.id : "";
              const title = n.kind === "step" ? n.step.title : n.kind === "yours" ? n.it.words : "";
              return (
                <li key={f} className="asksLine">
                  <span className="asksLineText asksNeeds">{title}</span>
                  {acts(f, title, "Answer")}
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {a.needs.length === 0 && a.state === "done" && <p className="asksQuiet">Done. Nothing needs you here.</p>}
      <section aria-label="Plan">
        <p className="asksLabel">Plan</p>
        {a.steps.length === 0 && <p className="asksQuiet">{a.state === "planning" ? "Planning…" : "No plan: the chat is all there is."}</p>}
        <ol className="asksLines">
          {a.steps.map((s) => (
            <Fragment key={s.step.id}>
              <li className={"asksLine asksStep " + s.mark} title={stepTip(s, home)}>
                <span className="asksMark" aria-hidden>
                  {MARK_GLYPH[s.mark]}
                </span>
                <span className="asksLineText">
                  {s.step.title}
                  {s.mark === "you" && <span className="asksNeeds"> · needs you</span>}
                  {outcomeOf(s) === "withdrawn" && <span className="asksQuiet"> · withdrawn</span>}
                  <BoxTime s={s.step} />
                </span>
                {acts("step:" + s.step.id, s.step.title)}
              </li>
              {runnersOf(s).map((it) => (
                <li key={it.key} className="asksLine asksRunner">
                  <span className="asksLineText">
                    {childName(it)}
                    <span className="asksQuiet"> · {tilde(it.folder!, home)}</span>
                    {statusWord(it) && <span className="asksQuiet"> · {statusWord(it)}</span>}
                  </span>
                  {acts(itemFocus(it), childName(it))}
                </li>
              ))}
            </Fragment>
          ))}
        </ol>
      </section>
      {(a.children?.length ?? 0) > 0 && (
        <section aria-label="Started here">
          <p className="asksLabel">Started here</p>
          <ul className="asksLines">
            {a.children!.map((it) => (
              <li key={it.key} className="asksLine" title={it.folder ? tilde(it.folder, home) : undefined}>
                <span className="asksLineText">
                  {it.title}
                  {it.folder && <span className="asksQuiet"> · {tilde(it.folder, home)}</span>}
                  {it.status && <span className="asksQuiet"> · {statusWord(it)}</span>}
                </span>
                {acts(itemFocus(it), childName(it))}
              </li>
            ))}
          </ul>
        </section>
      )}
      <section aria-label="Artifacts">
        <p className="asksLabel">Artifacts</p>
        {arts.length === 0 && <p className="asksQuiet">None yet. In the chat, + artifacts on a file or link adds it here.</p>}
        <ul className="asksLines">
          {arts.map((it) => {
            const f = itemFocus(it);
            const needs = it.kind === "ask" && !it.ask?.status;
            return (
              <li key={it.key} className="asksLine" title={it.ref}>
                <span className={"asksLineText" + (needs ? " asksNeeds" : "")}>
                  {artWords(it, a) + (it.made === "wrote" && it.kind === "file" ? " · wrote" : "")}
                </span>
                {acts(f, artWords(it, a).replace(/ · needs you$/, ""), needs ? "Review" : "Open")}
              </li>
            );
          })}
        </ul>
      </section>
    </div>
  );
}

/** A step's runners in another folder (a delegated step's owner there, a sub-agent's): the stream on its step, a line under it that opens its chat (docs/notes/stream-children.md, phase d). One in the ask's folder stays How it went's. */
const runnersOf = (s: StepView) => s.items.filter((it) => (it.kind === "owner" || it.kind === "agent") && it.folder && it.route === "chat");

/** Why the ask is not done, when it is work it started (phase e): the path's words, and the deepest node's item, which Open goes to (a Started here chat or a step's owner). */
function waitOf(a: Ask): { words: string; name: string; it?: Item } | undefined {
  const path = a.waits ?? [];
  const last = path[path.length - 1];
  if (!last) return undefined;
  const it = [...(a.children ?? []), ...a.steps.flatMap((s) => s.items)].find((i) => i.node?.id === last.id && i.route === "chat");
  const words = waitWords(a.root, path);
  return { words, name: words.split(" › ").pop()!, it };
}

/** A step's line's tip: who runs it, after what, where. */
function stepTip(s: StepView, home: string): string {
  return [s.mark === "doing" ? "working" : s.step.status, s.after, s.runner.label !== "root" ? "by a helper" + (s.runner.folder ? " in " + tilde(s.runner.folder, home) : "") : ""].filter(Boolean).join(" · ");
}

/** An artifact's words on its line: a proposal's name, a file's name in the ask's folder, a link. */
function artWords(it: Item, a: Ask): string {
  if (it.kind === "ask" && it.ask?.status) return closedLine(it.ask); // taken back: one line, never a need
  if (it.kind === "ask" && it.ask) {
    const n = it.ask.artifacts?.length ?? 0;
    const first = it.ask.artifacts?.[0];
    const name = n === 1 && first ? first.name || first.label : "";
    return (name || it.ask.stepTitle || it.ask.question) + (n > 1 ? ` · ${n} to review` : "") + " · needs you";
  }
  if (it.kind === "report") return "report" + (it.step ? " · step " + it.step : "");
  return itemWords(it, a);
}
