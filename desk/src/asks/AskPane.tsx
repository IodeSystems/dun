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

import { useEffect, useState } from "react";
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
import { MARK_GLYPH, isProposal, picksImages, refreshPlans, type PlanAsk, type PlanSession } from "../plans/plans";
import * as store from "../store";
import { AskItemView } from "../yourasks/AskItemView";
import { go, noteDiscussion, textOf, useDiscussions, useRoute } from "./data";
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
        {statusWord(it) && <span className="asksQuiet"> · {statusWord(it)}</span>}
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
  const label = s.mark === "you" ? "needs you" : s.mark === "doing" ? "working" : "";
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
            {s.runner.label !== "root" && " · by a helper"}
            {s.runner.folder && " in " + tilde(s.runner.folder, home)}
          </span>
        </span>
      </button>
      {s.items.length > 0 && <ul className="asksItems">{s.items.map((it) => row(it))}</ul>}
    </li>
  );
}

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
    const it = [...a.items, ...a.steps.flatMap((s) => s.items)].find((i) => i.key === k);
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
  const open = (f: string) => go({ focus: f, chat: false, discuss: false });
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
  const discuss = () => go({ discuss: true });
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
            onSent={(w) => {
              setSaid(w);
              void refreshPlans(x.host, true); // the rail's counts and the list move now (round 1: they did not on return)
            }}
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

/** How it went, opened: the ask's own chat. */
export function HowItWent({ a }: { a: Ask }) {
  const k = useHeld(a.root);
  return (
    <div className="asksChat">
      <ChatPane skey={k} waiting="Opening its chat…" />
    </div>
  );
}

// ---- an item's discussion: a lazy sub-agent session of its owner, opened
// in the standard chat (Carl 2026-12-21: "we should use the standard chat
// interface for starting the discussion"): beside the item on a laptop, in
// its place (Discuss) on a phone.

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
    const it = [...a.items, ...a.steps.flatMap((s) => s.items)].find((i) => i.key === f.slice(5));
    if (!it || it.route === "chat" || it.route === "own") return undefined;
    const name = it.ref ? it.ref.slice(it.ref.lastIndexOf("/") + 1) || it.ref : it.title;
    if (it.route === "item" && it.ref) return { of: { item: it.ref, made: it.made ?? "refers to", underStep: it.step }, s: it.owner.open, node: it.owner, about: name, ref: it.ref };
    if (it.step) return { of: { step: it.step, ask: "" }, s: a.root.open, node: a.root, prefill: it.ref ? `About ${it.ref}: ` : `About "${it.title}": `, about: name };
    return { s: a.root.open, node: a.root, about: name };
  }
  return undefined;
}

/** "Discuss this", on the right under the item: opens its discussion. */
function DiscussLink({ a, f }: { a: Ask; f: string }) {
  const r = useRoute();
  const phone = store.useStore((s) => s.phone); // its foot (ItemFoot) has it there
  if (phone || r.discuss || !discussTarget(a, f)) return null;
  return (
    <p className="asksDiscussLink">
      <button type="button" className="asksLink" onClick={() => go({ discuss: true })}>
        Discuss this
      </button>
    </p>
  );
}

/** The item in focus's discussion: its sub-agent's chat (ChatPane, the session window), the item named over it. */
export function DiscussPane({ a, focus, onClose }: { a: Ask; focus: string; onClose?: () => void }) {
  const f = focus || focusOf(a) || "";
  const t = discussTarget(a, f);
  const parent = useHeld(t?.node);
  const child = useDiscussions()[f];
  // Its discussion wrote the file: a new version, one tap from its preview (the phone's; a laptop shows both).
  const revised = store.useStore((st) => {
    const x = child && t?.ref ? st.sessions[child] : undefined;
    return !!x && textOf(x).wrote.some((p) => p === t!.ref || p.endsWith("/" + t!.ref));
  });
  if (!t) return null;
  return (
    <div className="asksSide" aria-label="Discussion">
      <p className="asksSideHead">
        <span className="asksSideTitle">About {t.about}</span>
        <span className="asksQuiet"> · discussion</span>
        <span className="grow" />
        {onClose && (
          <button type="button" className="asksLink" aria-label="Close the discussion" onClick={onClose}>
            ✕
          </button>
        )}
      </p>
      {revised && !onClose && (
        <button type="button" className="asksLink asksSeeIt" onClick={() => go({ discuss: false })}>
          new version ready · see it ›
        </button>
      )}
      {t.of ? (
        <ItemDiscussion key={f} chat host={a.host} s={t.s} parent={"review" in t.of ? "" : parent} of={t.of} prefill={t.prefill} title="" onAgent={(k) => noteDiscussion(f, k)} />
      ) : (
        <ChatPane skey={parent} waiting="Opening its chat…" />
      )}
    </div>
  );
}

/** The phone's switch over an item with a discussion: Preview | Discuss (·N when it has messages). */
export function ItemSwitch({ a, focus }: { a: Ask; focus: string }) {
  const r = useRoute();
  const f = focus || focusOf(a) || "";
  const child = useDiscussions()[f];
  // The person's messages: not its brief (dun's first message to it).
  const n = store.useStore((s) => (child ? s.sessions[child]?.items.filter((i, k) => i.kind === "user" && !i.auto && k > 0 && !/^\[|^discuss one item/i.test(i.text)).length ?? 0 : 0));
  if (!discussTarget(a, f)) return null;
  return (
    <p className="asksSwitchTabs" role="tablist">
      <button type="button" role="tab" aria-selected={!r.discuss} className={!r.discuss ? "on" : ""} onClick={() => go({ discuss: false })}>
        Preview
      </button>
      <button type="button" role="tab" aria-selected={!!r.discuss} className={r.discuss ? "on" : ""} onClick={() => go({ discuss: true })}>
        Discuss{n > 0 && <span className="asksNeeds"> ·{n}</span>}
      </button>
    </p>
  );
}

/** Under the preview on a phone, while its discussion works: one line of what it is doing, which opens it. */
export function DiscussPeek({ a, focus }: { a: Ask; focus: string }) {
  const f = focus || focusOf(a) || "";
  const child = useDiscussions()[f];
  const peek = store.useStore((s) => {
    const x = child ? s.sessions[child] : undefined;
    if (!x || !x.working) return "";
    const last = [...x.items].reverse().find((i) => i.kind === "agent" && i.text);
    return last && "text" in last ? last.text.split("\n").find((l) => l.trim()) ?? "" : "…";
  });
  if (!peek) return null;
  return (
    <button type="button" className="asksPeek" onClick={() => go({ discuss: true })}>
      <span className="asksQuiet">discussion · writing… </span>
      {peek}
    </button>
  );
}

/** The phone's foot under a preview: ‹ k of n › through the items of its step, and Discuss this on the right. */
export function ItemFoot({ a, focus }: { a: Ask; focus: string }) {
  const f = focus || focusOf(a) || "";
  const all = [...a.items, ...a.steps.flatMap((s) => s.items)];
  const it = f.startsWith("item:") ? all.find((i) => i.key === f.slice(5)) : undefined;
  const sibs = it ? (it.step ? a.steps.find((s) => s.step.id === it.step)?.items ?? [] : a.items) : [];
  const k = it ? sibs.indexOf(it) : -1;
  const can = !!discussTarget(a, f);
  if (sibs.length < 2 && !can) return null;
  return (
    <p className="asksFoot">
      {sibs.length > 1 && k >= 0 && (
        <>
          <button type="button" className="asksLink" aria-label="The item before" disabled={k === 0} onClick={() => go({ focus: itemFocus(sibs[k - 1]) })}>
            ‹
          </button>
          <span className="asksQuiet">
            {" "}
            {k + 1} of {sibs.length}{" "}
          </span>
          <button type="button" className="asksLink" aria-label="The next item" disabled={k === sibs.length - 1} onClick={() => go({ focus: itemFocus(sibs[k + 1]) })}>
            ›
          </button>
        </>
      )}
      <span className="grow" />
      {can && (
        <button type="button" className="asksLink" onClick={() => go({ discuss: true })}>
          Discuss this
        </button>
      )}
    </p>
  );
}
