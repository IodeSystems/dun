// One ask, open (docs/asks.md "The Asks view"; the mockup's 2-ask): on the
// left its first words, its plan as itemized steps (the mark, the title,
// "after N", the step's runner and its folder when it is not the ask's)
// and under each step its items, spawned, linked or delivered; How it
// went folded at the bottom, its chat when opened. On the right the item
// in focus, open, through the components the desk has: an ask's card
// parts (ProposalDoc, DocumentPane, AskAnswerBar: Approve on the right,
// Send back and Discuss on the left), a step, a file or link with its
// discussion (ItemDiscussion), a session's own chat (ChatPane). A step
// waiting on the person focuses its ask.

import { useEffect, useRef, useState } from "react";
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
import { MARK_GLYPH, isProposal, picksImages, type PlanAsk } from "../plans/plans";
import * as store from "../store";
import { AskItemView } from "../yourasks/AskItemView";
import { go, useRoute } from "./data";
import { focusOf, fromText, howText, shortPath, type Ask, type Item, type StepView } from "./model";

const itemFocus = (it: Item) => (it.kind === "ask" && it.ask ? "ask:" + it.ask.id : "item:" + it.key);

/** The ask's left side: its words, its plan and its items, How it went. */
export function AskPlan({ a, focus, onFocus }: { a: Ask; focus: string; onFocus: (f: string) => void }) {
  const r = useRoute();
  const tools = store.useStore((s) => {
    const x = s.sessions[skeyOf(a.root)];
    return x ? Object.keys(x.tools).length : undefined;
  });
  const home = store.homeOf(a.host);
  const row = (it: Item, depth = 1) => (
    <li key={it.key}>
      <button type="button" className={"asksItem" + (focus === itemFocus(it) ? " on" : "")} style={{ paddingLeft: depth * 18 + "px" }} onClick={() => onFocus(itemFocus(it))}>
        <span className="asksArrow" aria-hidden>
          ↳
        </span>{" "}
        {itemWords(it, a)}
        {it.status && <span className="asksQuiet"> · {it.status}</span>}
        {it.made && <span className="asksQuiet"> · {it.made}</span>}
        {it.folder && <span className="asksQuiet"> · in {tilde(it.folder, home)}</span>}
      </button>
    </li>
  );
  return (
    <div className="asksPlan">
      {a.words && a.words !== a.title && <p className="asksWords">“{a.words}”</p>}
      {a.linkedFrom.map((l) => (
        <p key={l.ask + l.step} className="asksQuiet">
          <button type="button" className="asksLink" onClick={() => go({ ask: l.ask, focus: "" })}>
            linked from {l.title} · step {l.step}
          </button>
        </p>
      ))}
      {a.items.length > 0 && <ul className="asksItems">{a.items.map((it) => row(it, 0))}</ul>}
      {a.steps.length > 0 && (
        <>
          <p className="asksLabel">Plan</p>
          <ol className="asksSteps" aria-label="Plan">
            {a.steps.map((s) => (
              <StepRow key={s.step.id} s={s} on={focus === "step:" + s.step.id} onFocus={onFocus} row={row} home={home} />
            ))}
          </ol>
        </>
      )}
      {a.steps.length === 0 && a.state === "planning" && <p className="asksQuiet">No plan yet: it is reading and planning.</p>}
      <button type="button" className="asksHow" aria-expanded={r.chat} onClick={() => go({ chat: !r.chat })}>
        {r.chat ? "▾" : "▸"} {howText(tools, a)}
      </button>
    </div>
  );
}

function StepRow({ s, on, onFocus, row, home }: { s: StepView; on: boolean; onFocus: (f: string) => void; row: (it: Item, depth?: number) => React.ReactNode; home: string }) {
  const ask = s.items.find((i) => i.kind === "ask" && i.ask);
  const label = s.mark === "you" ? "waiting on you" : s.mark === "doing" ? "working" : "";
  return (
    <li className={"asksStep " + s.mark}>
      <button type="button" className={"asksStepHead" + (on ? " on" : "")} onClick={() => onFocus(s.mark === "you" && ask ? itemFocus(ask) : "step:" + s.step.id)}>
        <span className="asksMark" aria-hidden>
          {MARK_GLYPH[s.mark]}
        </span>
        <span className="asksStepTitle">
          {s.step.title}
          <span className="asksQuiet">
            {label && " · " + label}
            {s.after && " · " + s.after}
            {s.runner.label !== "root" && " · " + s.runner.label}
            {s.runner.folder && " in " + tilde(s.runner.folder, home)}
          </span>
        </span>
      </button>
      {s.items.length > 0 && <ul className="asksItems">{s.items.map((it) => row(it))}</ul>}
    </li>
  );
}

/** An item's words in the plan: what it is, then its title. */
function itemWords(it: Item, a: Ask): string {
  switch (it.kind) {
    case "agent":
      return "sub-agent · " + it.title;
    case "owner":
      return "handed to · " + it.title;
    case "linked":
      return "needs · " + it.title;
    case "ask":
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

/** The item in focus, open. */
export function FocusPane({ a, focus }: { a: Ask; focus: string }) {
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
    const it = [...a.items, ...a.steps.flatMap((s) => s.items)].find((i) => i.key === k);
    if (it) return <ItemFocus key={it.key} a={a} it={it} />;
  }
  return <Overview a={a} />;
}

/** Nothing waits on the person: where it stands. */
function Overview({ a }: { a: Ask }) {
  return (
    <div className="asksFocus">
      <p className="asksLabel">{a.state === "done" ? "Done" : a.state === "planning" ? "Planning" : "Working"}</p>
      <h2 className="asksFocusTitle">{a.title}</h2>
      {a.signal && <p className="asksSignal">{a.signal}</p>}
      <p className="asksQuiet">Nothing waits on you here. Pick a step or an item to open it.</p>
    </div>
  );
}

/** An ask (a proposal, a question, a live request): its itemized head, its content and its answer, and its discussion. */
function AskFocus({ a, x }: { a: Ask; x: PlanAsk }) {
  const [said, setSaid] = useState("");
  const [pick, setPick] = useState<number | undefined>();
  const discussRef = useRef<HTMLDivElement>(null);
  const copy = askCopy(x);
  const step = a.steps.find((s) => s.step.id === x.step);
  const n = x.artifacts?.length ?? 0;
  const head = step ? `Step ${x.step}${n > 1 ? ` · ${n} to review` : ""}` : x.step ? "Step " + x.step : "";
  const discuss = () => discussRef.current?.querySelector("textarea")?.focus();
  const owner = a.tree.find((t) => t.id === x.session || t.open.sessionId === x.sessionId) ?? a.root;
  const ownerKey = useHeld(x.review ? undefined : owner);
  const parent = x.review ? "" : ownerKey;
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
      {x.live ? (
        <AskCard a={x} bare />
      ) : said ? (
        <p className="plSaid" role="status">
          Sent: {said}
        </p>
      ) : (
        <>
          {isProposal(x) ? <ProposalDoc a={x} /> : copy && <DocumentPane doc={copy} host={x.host} cwd={x.cwd} selected={pick} onSelect={picksImages(x) ? setPick : undefined} />}
          <AskAnswerBar a={x} pick={pick} onSent={setSaid} onDiscuss={x.review ? undefined : discuss} sendBack />
        </>
      )}
      {!x.live && (
        <div className="asksDiscuss" ref={discussRef}>
          <p className="asksLabel">Discuss this</p>
          {x.review ? (
            <ItemDiscussion host={x.host} s={x} parent="" of={{ review: x.id }} placeholder="Ask about it or change it" />
          ) : x.step ? (
            <ItemDiscussion host={x.host} s={owner.open} parent={parent} of={{ step: x.step, ask: x.id }} placeholder="Ask about it or change it" />
          ) : (
            <ChatPane skey={parent} waiting="Opening its chat…" />
          )}
        </div>
      )}
    </div>
  );
}

/** A step: its state, what it is done when, its body, who runs it, its items; its discussion when it has items. */
function StepFocus({ a, s }: { a: Ask; s: StepView }) {
  const home = store.homeOf(a.host);
  const owner = a.root;
  const discussable = s.items.length > 0;
  const parent = useHeld(owner);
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
          {s.runner.label === "root" ? "the ask's own agent" : s.runner.label}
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
      {discussable && (
        <div className="asksDiscuss">
          <p className="asksLabel">Discuss this</p>
          <ItemDiscussion host={a.host} s={owner.open} parent={parent} of={{ step: s.step.id, ask: "" }} placeholder="Ask about this step or what it made" />
        </div>
      )}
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
  const ownerKey = useHeld(it.route === "item" ? it.owner : it.route === "chat" ? undefined : a.root);
  const head = (
    <>
      <p className="asksLabel">{fromText(a, it)}</p>
      <h2 className="asksFocusTitle">{itemWords(it, a)}</h2>
      {(it.made || it.folder || it.status) && (
        <p className="asksQuiet">{[it.made, it.status, it.folder ? "in " + tilde(it.folder, home) : ""].filter(Boolean).join(" · ")}</p>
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
  const quote = it.ref ? `About ${it.ref}: ` : `About "${it.title}": `;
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
      <div className="asksDiscuss">
        <p className="asksLabel">Discuss this</p>
        {it.route === "item" && it.ref ? (
          <ItemDiscussion host={a.host} s={owner.open} parent={ownerKey} of={{ item: it.ref, made: it.made ?? "refers to", underStep: it.step }} placeholder={it.made === "wrote" ? "Ask about it or change it" : "Ask about it; a change is proposed to you first"} />
        ) : it.step ? (
          <ItemDiscussion host={a.host} s={a.root.open} parent={ownerKey} of={{ step: it.step, ask: "" }} prefill={quote} placeholder="Ask about it" />
        ) : (
          <ChatPane skey={ownerKey} waiting="Opening its chat…" />
        )}
      </div>
    </div>
  );
}

/** How it went, opened: the ask's own chat. */
export function HowItWent({ a }: { a: Ask }) {
  const k = useHeld(a.root);
  return (
    <div className="asksChat">
      <ChatPane skey={k} waiting="Opening its chat…" />
    </div>
  );
}
