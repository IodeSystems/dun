// Your asks (docs/asks.md "Your questions and requests: the other
// direction"; Carl's mockups YourAsks and Journal): what the person asked
// across every host's sessions, grouped by session, each row their words,
// kind · state, the resolution on the right and the state's dot. Open,
// Archived (the journal: a day at a time, newest first, one line each)
// or All; a search over the words, resolutions and session names. Filtered
// to one chat and its sub-agents as Waiting on you is. Signals only: no
// boxes, nothing opens by itself.

import { useState } from "react";
import * as store from "../store";
import { usePlans } from "../plans/plans";
import { queueOf } from "../plans/waitqueue";
import { actOn, bySession, clock, dotOf, endOf, headCount, inChat, inView, journalDays, marks, matches, metaOf, sessionLabel, useYours, type YourAsk, type YView } from "./yourasks";
import "./yourasks.css";

/** text with q's matches marked. */
export function Marked({ text, q }: { text: string; q: string }) {
  return (
    <>
      {marks(text, q).map((m, i) => (m.on ? <mark key={i}>{m.t}</mark> : <span key={i}>{m.t}</span>))}
    </>
  );
}

export function YourAsksView({ view, of }: { view: YView; of?: string }) {
  const st = store.useStore((s) => s);
  const all = useYours(st);
  const plans = usePlans(st);
  const waitN = queueOf(plans.asks, plans.askSteps, [], [], plans.answered).length;
  const [q, setQ] = useState("");
  const now = Date.now();
  const scoped = of ? all.filter((it) => inChat(it, of)) : all;
  const shown = inView(scoped, view).filter((it) => matches(it, q));
  const go = (v: YView) => store.openYourAsks(v, "new", of);
  const chatName = of ? sessionLabel(scoped[0] ?? { name: "", workspace: "", open: { agent: "", sessionId: of.split("/").slice(2).join("/"), cwd: "" } }) : "";
  const answered = scoped.filter((it) => !it.archived && it.state === "answered");
  const archiveAnswered = (items: YourAsk[], of?: string) => {
    for (const host of new Set(items.map((i) => i.host))) void actOn(host, { op: "archive_answered", of }).catch(() => {});
  };
  return (
    <div className="pane yaWin" aria-label="Your asks">
      <div className="yaBar">
        <span className="yaTitle yaHead">Your asks</span>
        <span>{headCount(scoped)}</span>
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
        <Journal items={shown} q={q} now={now} />
      ) : (
        <>
          <OpenList items={shown.filter((it) => !it.archived)} all={all} q={q} now={now} onArchive={archiveAnswered} />
          {view === "all" && <Journal items={shown} q={q} now={now} />}
        </>
      )}
      {shown.length === 0 && <p className="yaNone">{q.trim() ? "Nothing matches." : view === "archived" ? "Nothing archived yet." : "Nothing you asked is open."}</p>}
    </div>
  );
}

function OpenList({ items, all, q, now, onArchive }: { items: YourAsk[]; all: YourAsk[]; q: string; now: number; onArchive: (items: YourAsk[], of?: string) => void }) {
  return (
    <>
      {bySession(items).map((g) => {
        const answered = g.items.filter((it) => it.state === "answered");
        return (
          <section key={g.key} className="yaGroup" aria-label={g.label}>
            <h3 className="yaSess">
              {g.label}
              {answered.length > 0 && (
                <button type="button" className="yaLink yaHover" onClick={() => onArchive(answered, g.items[0].session)}>
                  Archive answered
                </button>
              )}
            </h3>
            <ul className="yaRows">
              {g.items.map((it) => (
                <li key={it.host + it.id}>
                  <button type="button" className="yaRow" onClick={() => store.openYourAsk(it.host, it.id)}>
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
          </section>
        );
      })}
    </>
  );
}

function Journal({ items, q, now }: { items: YourAsk[]; q: string; now: number }) {
  return (
    <>
      {journalDays(items, now).map((d) => (
        <section key={d.day} className="yaDay" aria-label={d.day}>
          <h3 className="yaDayHead">{d.day}</h3>
          <ul className="yaRows">
            {d.items.map((it) => {
              const end = endOf(it);
              const gone = end.word === "dropped";
              return (
                <li key={it.host + it.id}>
                  <button type="button" className={"yaRow yaJ" + (gone ? " gone" : "")} onClick={() => store.openYourAsk(it.host, it.id)}>
                    <span className="yaMeta">{it.kind}</span>
                    <span>
                      <span className="yaWords">
                        "<Marked text={it.words} q={q} />"
                      </span>
                      <span className="yaMeta">
                        <span className="yaKindIn">{it.kind} · </span>
                        <Marked text={sessionLabel(it)} q={q} /> · {end.word} {clock(it.archived!)}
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
