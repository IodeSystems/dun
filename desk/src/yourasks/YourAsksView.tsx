// Your asks (docs/asks.md "Your questions and requests: the other
// direction"; Carl's mockups YourAsks and Journal): what the person asked
// across every host's sessions, grouped by session, each row their words,
// kind · state, the resolution on the right and the state's dot. Open,
// Archived (the journal: a day at a time, newest first, one line each)
// or All; a search over the words, resolutions and session names. Filtered
// to one chat and its sub-agents as Waiting on you is. Signals only: no
// boxes, nothing opens by itself.
//
// Going through it (Carl 2026-12-28: "I constantly go through my asks,
// they disappear, and I can't get back to the list again"): an item opens
// in this window with Back to this list; Accept, Drop and Reopen there
// come back here. A row acted on stays in its place, its new state on it,
// until the person leaves the list (store.YoursList kept). With nothing
// open, it says so, and the way to what is done.

import { useState } from "react";
import { folderName } from "../hosts";
import * as store from "../store";
import { openAsk } from "../plans/ChatAsks";
import { answeredByRoot, decisionsByRoot, reverseDecision, usePlans, type Decision, type PlanAsk } from "../plans/plans";
import { whenText } from "../plans/AskFullView";
import { openAsker } from "../plans/AskCard";
import { loggedNow } from "../recent";
import { queueOf } from "../plans/waitqueue";
import { actOn, bySession, clock, dotOf, endOf, headCount, inChat, inView, journalDays, keyOf, listed, marks, matches, metaOf, sessionLabel, useYours, type YourAsk, type YView } from "./yourasks";
import "./yourasks.css";

/** text with q's matches marked. */
export function Marked({ text, q }: { text: string; q: string }) {
  return (
    <>
      {marks(text, q).map((m, i) => (m.on ? <mark key={i}>{m.t}</mark> : <span key={i}>{m.t}</span>))}
    </>
  );
}

export function YourAsksView({ view, of, kept }: { view: YView; of?: string; kept?: Record<string, string> }) {
  const st = store.useStore((s) => s);
  const all = useYours(st);
  const plans = usePlans(st);
  const waitN = queueOf(plans.asks, plans.askSteps, [], [], plans.answered).length;
  const [q, setQ] = useState("");
  const now = Date.now();
  const scoped = of ? all.filter((it) => inChat(it, of)) : all;
  const found = scoped.filter((it) => matches(it, q));
  const list = listed(found, kept);
  const shown = view === "open" ? list.open : view === "archived" ? list.journal : found;
  const go = (v: YView) => store.openYourAsks(v, "new", of);
  const here: store.YoursList = { yours: view, ...(of ? { of } : {}), ...(kept ? { kept } : {}) };
  const openOne = (it: YourAsk) => store.openYourAsk(it.host, it.id, "new", here);
  const noneOpen = scoped.every((it) => it.archived);
  const doneN = scoped.filter((it) => it.archived).length;
  const chatName = of ? sessionLabel(scoped[0] ?? { name: "", workspace: "", open: { agent: "", sessionId: of.split("/").slice(2).join("/"), cwd: "" } }) : "";
  const answered = scoped.filter((it) => !it.archived && it.state === "answered");
  // The asks put to the person that closed, by root session (docs/asks.md "Closed asks"); a root archived is left out.
  const archivedRoot = (host: string, root: string) => !!loggedNow()[host]?.find((r) => r.sessionId === root)?.archived;
  // A question decided for the person that has its decision record is listed under Decided for you, not Answered (docs/asks.md "Decided for you").
  const recorded = new Set(plans.decisions.filter((d) => d.ask).map((d) => d.host + "\n" + d.ask));
  const closedAll = answeredByRoot(plans.closed.filter((a) => !(a.status === "decided" && recorded.has(a.host + "\n" + a.id))), [...plans.plans, ...plans.finished], archivedRoot);
  const ofKey = of ? of.split("/")[0] + "\n" + of.split("/").slice(2).join("/") : "";
  const closedHere = of ? new Map([...closedAll].filter(([k]) => k === ofKey)) : closedAll;
  const decidedAll = decisionsByRoot(plans.decisions, [...plans.plans, ...plans.finished], archivedRoot);
  const decidedHere = of ? new Map([...decidedAll].filter(([k]) => k === ofKey)) : decidedAll;
  const archiveAnswered = (items: YourAsk[], of?: string) => {
    for (const host of new Set(items.map((i) => i.host))) void actOn(host, { op: "archive_answered", of }).catch(() => {});
  };
  return (
    <div className="pane yaWin" aria-label="Your asks">
      <div className="yaBar">
        <span className="yaTitle yaHead">Your asks</span>
        {!noneOpen && <span>{headCount(scoped)}</span>}
        {waitN > 0 && (
          <button type="button" className="yaQuiet" onClick={() => store.openQueue("", "new", of)}>
            Waiting on you {waitN}
          </button>
        )}
        {view === "open" && answered.length > 0 && (
          <button type="button" className="yaQuiet" onClick={() => archiveAnswered(answered, of ? answered[0].session : undefined)} title="Archive every answered question here; done requests stay for you to check">
            Archive answered
          </button>
        )}
        <span className="yaFill" />
        <span className="yaViews">
          {(["open", "archived", "all"] as YView[]).map((v) => (
            <button key={v} type="button" className="yaView" aria-pressed={view === v} onClick={() => go(v)}>
              {v === "open" ? "Open" : v === "archived" ? "Archived" : "All"}
            </button>
          ))}
        </span>
      </div>
      {of && (
        <p className="yaScope">
          {chatName}, and its sub-agents ·{" "}
          <button type="button" className="yaLink" onClick={() => store.openYourAsks(view)}>
            Show all
          </button>
        </p>
      )}
      {view !== "open" && (
        <div className="yaSearch">
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search your asks" aria-label="Search your asks" />
          {q.trim() && (
            <span className="yaMeta">
              {shown.length} of {inView(scoped, view).length} {view === "archived" ? "archived " : ""}match
            </span>
          )}
        </div>
      )}
      {view === "archived" ? (
        <Journal items={list.journal} at={list.at} q={q} now={now} onOpen={openOne} />
      ) : (
        <>
          <OpenList items={list.open} all={all} q={q} now={now} onArchive={archiveAnswered} onOpen={openOne} closed={closedHere} decided={decidedHere} />
          {view === "all" && <Journal items={list.journal} at={list.at} q={q} now={now} onOpen={openOne} />}
        </>
      )}
      {view === "open" && noneOpen ? (
        <div className="yaNone">
          <p>Nothing you asked is open.</p>
          {doneN > 0 && (
            <button type="button" className="yaLink" onClick={() => go("archived")}>
              Done: {doneN}
            </button>
          )}
        </div>
      ) : (
        shown.length === 0 && <p className="yaNone">{q.trim() ? "Nothing matches." : view === "archived" ? "Nothing archived yet." : "Nothing you asked is open."}</p>
      )}
    </div>
  );
}

function OpenList({ items, all, q, now, onArchive, onOpen, closed, decided }: { items: YourAsk[]; all: YourAsk[]; q: string; now: number; onArchive: (items: YourAsk[], of?: string) => void; onOpen: (it: YourAsk) => void; /** The closed asks put to the person, by group key. */ closed: Map<string, PlanAsk[]>; /** The calls made for the person, by group key. */ decided: Map<string, Decision[]> }) {
  const groups = bySession(items);
  const alone = [...new Set([...closed.keys(), ...decided.keys()])].filter((k) => !groups.some((g) => g.key === k));
  return (
    <>
      {groups.map((g) => {
        const answered = g.items.filter((it) => !it.archived && it.state === "answered");
        return (
          <section key={g.key} className="yaGroup" aria-label={g.label}>
            <h3 className="yaSess">
              {g.label}
              {answered.length > 0 && (
                <button type="button" className="yaLink yaHover" onClick={() => onArchive(answered, g.root)}>
                  Archive answered
                </button>
              )}
            </h3>
            <ul className="yaRows">
              {g.items.map((it) => (
                <li key={keyOf(it)}>
                  <button type="button" className={"yaRow" + (it.archived ? " was" : "")} onClick={() => onOpen(it)}>
                    <span className={"yaDot " + dotOf(it)} aria-label={dotOf(it) || "archived"} />
                    <span>
                      <span className="yaWords">
                        "<Marked text={it.words} q={q} />"
                      </span>
                      <span className="yaMeta">{metaOf(it, now, all)}</span>
                    </span>
                    <span className="yaRes">
                      <Marked text={it.resolution} q={q} />
                    </span>
                  </button>
                </li>
              ))}
            </ul>
            {decided.get(g.key) && <DecidedFold ds={decided.get(g.key)!} />}
            {closed.get(g.key) && <AnsweredFold asks={closed.get(g.key)!} />}
          </section>
        );
      })}
      {alone.map((k) => {
        const l = closed.get(k), ds = decided.get(k);
        const label = l ? rootLabel(l[0]) : decisionRootLabel(ds![0]);
        return (
          <section key={k} className="yaGroup" aria-label={label}>
            <h3 className="yaSess">{label}</h3>
            {ds && <DecidedFold ds={ds} />}
            {l && <AnsweredFold asks={l} />}
          </section>
        );
      })}
    </>
  );
}

/** A root's label for its closed asks alone: the asking session's folder and name. */
const rootLabel = (a: PlanAsk) => [folderName(a.cwd), a.goal].filter(Boolean).join(" · ") || a.sessionId;

/** A root's label for its decisions alone: the deciding session's folder and name. */
const decisionRootLabel = (d: Decision) => [folderName(d.cwd), d.name].filter(Boolean).join(" · ") || d.sessionId;

/** How a decision came to be made, in plain words (proto.Decision's source). */
const sourceWords: Record<Decision["source"], string> = {
  ask: "it closed your question without your answer",
  brief: "your ask, completed before work started",
  deadline: "a deadline passed: it switched to the fallback",
  agent: "its own call",
};

/** What agents decided for the person in the root's tree (docs/asks.md "Decided for you"): folded to one line, "Decided for you N"; open, a row each, newest first: the question, the choice. A row opens to its reasoning and Reverse. */
function DecidedFold({ ds }: { ds: Decision[] }) {
  const [open, setOpen] = useState(false);
  const [shown, setShown] = useState("");
  return (
    <div className="yaAnswered">
      <button type="button" className="yaLink yaFold" aria-expanded={open} onClick={() => setOpen(!open)}>
        Decided for you {ds.length}
      </button>
      {open && (
        <ul className="yaRows" aria-label="Decided for you">
          {ds.map((d) => {
            const k = d.host + "\n" + d.id;
            return (
              <li key={k}>
                <button type="button" className={"yaRow" + (d.reversed ? " was" : "")} aria-expanded={shown === k} onClick={() => setShown(shown === k ? "" : k)}>
                  <span className="yaDot" aria-hidden />
                  <span>
                    <span className="yaWords">{d.question}</span>
                    <span className="yaMeta">{[d.step && "step " + d.step, whenText(d.at)].filter(Boolean).join(" · ")}</span>
                  </span>
                  <span className="yaRes">{d.reversed ? "reversed" : d.choice}</span>
                </button>
                {shown === k && <DecisionReasoning d={d} />}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

/** A decision opened: who decided, what, why, what it went by, how it came to be; Open (the question it was, for source ask; else the deciding chat); Reverse on the right, the person's words for the deciding session. A reversed one says what they said. */
function DecisionReasoning({ d }: { d: Decision }) {
  const [words, setWords] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [sent, setSent] = useState("");
  const go = () => {
    setBusy(true);
    setErr("");
    reverseDecision(d.host, d.id, words.trim()).then(
      (s) => setSent(s),
      (e: unknown) => setErr(e instanceof Error ? e.message : String(e)),
    ).finally(() => setBusy(false));
  };
  return (
    <div className="yaDecision" aria-label="Its reasoning">
      <p className="yaProse">{"Chose: " + d.choice}</p>
      {d.why && <p className="yaRel">{"Why: " + d.why}</p>}
      {d.evidence.length > 0 && <p className="yaRel">{"Went by: " + d.evidence.join(", ")}</p>}
      <p className="yaRel">{[d.name || folderName(d.cwd) || "the agent", sourceWords[d.source]].join(": ")}</p>
      <p className="yaRel">
        {d.source === "ask" && d.ask ? (
          <button type="button" className="yaLink" onClick={() => openAsk(d.host, d.ask)}>
            Open the question
          </button>
        ) : (
          <button type="button" className="yaLink" onClick={() => openAsker(d.host, d)}>
            Open the chat
          </button>
        )}
      </p>
      {d.reversed ? (
        <p className="yaRel">{`You reversed it ${whenText(d.reversed.at)}: "${d.reversed.words}"`}</p>
      ) : sent ? (
        <p className="yaRel" role="status">{"Sent: " + sent}</p>
      ) : (
        <div className="yaEdit">
          <input value={words} onChange={(e) => setWords(e.target.value)} placeholder="What to do instead" aria-label="What to do instead" disabled={busy} />
          <button type="button" className="primary" disabled={busy || !words.trim()} onClick={go}>
            Reverse
          </button>
        </div>
      )}
      {err && <p className="yaErr">{err}</p>}
    </div>
  );
}

/** What closed of what the root's tree asked the person: folded to one line, "Answered N"; open, a row each, newest first, opening the ask's record. */
function AnsweredFold({ asks }: { asks: PlanAsk[] }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="yaAnswered">
      <button type="button" className="yaLink yaFold" aria-expanded={open} onClick={() => setOpen(!open)}>
        Answered {asks.length}
      </button>
      {open && (
        <ul className="yaRows" aria-label="Answered">
          {asks.map((a) => (
            <li key={a.host + "\n" + a.id}>
              <button type="button" className="yaRow was" onClick={() => openAsk(a.host, a.id, "new", a)}>
                <span className="yaDot" aria-hidden />
                <span>
                  <span className="yaWords">{a.question || a.use}</span>
                  <span className="yaMeta">{[a.step && "step " + a.step, whenText(a.answer?.at || a.edits?.at(-1)?.at || a.at || "")].filter(Boolean).join(" · ")}</span>
                </span>
                <span className="yaRes">{closedWords(a)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** A closed ask's row's right side: the answer's words, else how it closed. */
function closedWords(a: PlanAsk): string {
  if (a.status === "answered") return (a.answer?.words ?? "answered").replace(/^step [^:]+: /, "");
  if (a.status === "withdrawn") return "withdrawn";
  if (a.status === "decided") return "decided for you" + (a.account ? ": " + a.account : "");
  return "closed with no answer";
}

function Journal({ items, at, q, now, onOpen }: { items: YourAsk[]; at: (it: YourAsk) => string | undefined; q: string; now: number; onOpen: (it: YourAsk) => void }) {
  return (
    <>
      {journalDays(items, now, undefined, at).map((d) => (
        <section key={d.day} className="yaDay" aria-label={d.day}>
          <h3 className="yaDayHead">{d.day}</h3>
          <ul className="yaRows">
            {d.items.map((it) => {
              const end = endOf(it);
              const gone = end.word === "dropped";
              return (
                <li key={keyOf(it)}>
                  <button type="button" className={"yaRow yaJ" + (gone ? " gone" : "")} onClick={() => onOpen(it)}>
                    <span className="yaMeta">{it.kind}</span>
                    <span>
                      <span className="yaWords">
                        "<Marked text={it.words} q={q} />"
                      </span>
                      <span className="yaMeta">
                        <span className="yaKindIn">{it.kind} · </span>
                        <Marked text={sessionLabel(it)} q={q} /> · {end.word} {it.archived ? clock(it.archived) : ""}
                      </span>
                    </span>
                    <span className="yaRes">{gone && end.note ? "dropped: " + end.note : <Marked text={it.resolution} q={q} />}</span>
                  </button>
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </>
  );
}
