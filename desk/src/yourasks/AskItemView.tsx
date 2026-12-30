// One of your asks (Carl's mockup AskItem): the words, the message they
// came from with re-word, split, merge and drop, the done when, the
// condensed resolution with its sources and evidence, what it led to and
// came from; Reopen, and Accept as the primary action on the right.
// Accept, drop and reopen are the person's alone: they go by the host's
// route, never through an agent.
//
// Below it, its discussion (Carl 2026-12-19: "when reviewing an ask, it
// should also have the chat interface (lazy subagent off of the parent
// session again) - to allow the user to discuss, refine, or correct it"):
// the plan items' one discussion per item (plans/Discussion.tsx), keyed
// by the ask, a sub-agent of the session it was heard in, started by the
// person's first message. What it suggests (its words, condensed answer,
// done when) is shown with Dismiss and Apply; applying is the person's
// click. Their confirmation (Accept) or correction (re-word, done when,
// a suggestion applied) is told to that session by dund once, with their
// own words in the discussion (saidIn).
//
// Its page is a chat screen (Carl 2026-12-26: "It should be a chat layout,
// with a scroll collapsible header"; "The ask itself should be an item in
// the chat history"): the bar, then the discussion's one scroll, the ask
// its first item, the composer at the bottom. Read up past it, the bar
// names it in one line (the TUI's head bar, tui_view.go scrollOverlay:
// shown only once what it names is out of view), a tap scrolls back to it.
// The ask's versions are not events with a place in the discussion: the
// item is its current words.
//
// Back (Carl 2026-12-28: "they disappear, and I can't get back to the
// list again"): "‹ Your asks" in its bar returns to the list it was opened
// from (its view, its chat, its kept rows), Open when it was opened from
// elsewhere. Accept, Drop and Reopen end the person's look at it: the
// window returns to that list, the row in its place with its new state.
// Not the next item: the person picks the next from the list, and the
// list confirms the act. Re-word, split, done when and a suggestion stay
// on the item: they refine it.

import { useState } from "react";
import { sessionKey } from "../hosts";
import * as store from "../store";
import { baseName } from "../artifact/diff";
import { openFile } from "../editor/open";
import { openAsker } from "../plans/AskCard";
import { ItemDiscussion, toItem, useAway } from "../plans/Discussion";
import { actOn, actWords, ago, clock, fixWords, keyOf, met, lessonWords, saidIn, sessionLabel, stateAt, useYours, workOn, type YourAsk } from "./yourasks";
import "./yourasks.css";

type Edit = "" | "reword" | "split" | "merge" | "drop" | "doneWhen";

/** "question · answered 4m ago by the main agent", "request · working · sub-agent 3". */
export function itemHead(it: YourAsk, now: number): string {
  const by = it.history[it.history.length - 1]?.by === "you" ? "by you" : "by the main agent";
  const when = ago(stateAt(it), now);
  if (it.archived) return `${it.kind} · ${it.into ? "merged" : it.state} ${when} by you`;
  if (met(it)) return `${it.kind} · ${it.state} ${when} ${by}`;
  return [it.kind, it.waiting ? "waiting on you" : it.state, it.waiting || workOn(it), it.progress].filter(Boolean).join(" · ");
}

export function AskItemView({ host, id, back }: { host: string; id: string; back?: store.YoursList }) {
  const st = store.useStore((s) => s);
  const all = useYours(st);
  const it = all.find((x) => x.host === host && x.id === id);
  const [edit, setEdit] = useState<Edit>("");
  const [text, setText] = useState("");
  const [err, setErr] = useState("");
  const [disc, setDisc] = useState<string | undefined>(undefined); // its discussion's session, once there is one
  const [itemEl, setItemEl] = useState<HTMLElement | null>(null);
  const away = useAway(itemEl);
  const list: store.YoursList = back ?? { yours: "open" };
  const backBtn = (
    <button type="button" className="yaQuiet yaBack" onClick={() => store.backToYours(list)} title="Back to the list">
      ‹ Your asks
    </button>
  );
  if (!it)
    return (
      <div className="pane yaWin yaItem" aria-label="Your ask">
        <div className="yaBar">{backBtn}</div>
        <p className="yaNone">This ask is not on its host, or the host has not said yet.</p>
      </div>
    );
  // The list with this row kept where it was before the act (its first act's place, when it had one).
  const keptList = (): store.YoursList => {
    const k = keyOf(it);
    const kept = list.kept ?? {};
    return { ...list, kept: k in kept ? kept : { ...kept, [k]: it.archived ?? "" } };
  };
  const verdict = () => store.backToYours(keptList());
  const now = Date.now();
  const ledTo = all.filter((x) => x.host === host && x.from === it.id);
  const from = it.from ? all.find((x) => x.host === host && x.id === it.from) : undefined;
  const merged = all.filter((x) => x.host === host && it.merged.includes(x.id));
  const into = it.into ? all.find((x) => x.host === host && x.id === it.into) : undefined;
  const others = all.filter((x) => x.host === host && x.session === it.session && !x.archived && x.id !== it.id);
  const act = (body: Parameters<typeof actOn>[1], after?: () => void) => {
    setErr("");
    const said = disc ? saidIn(store.get().sessions[disc]?.items) : [];
    void actOn(host, { ...body, item: it.id, ...(said.length ? { said } : {}) })
      .then(() => {
        setEdit("");
        after?.();
      })
      .catch((e: Error) => setErr(e.message));
  };
  const start = (e: Edit, t = "") => {
    setEdit(e);
    setText(t);
  };
  const open = (x: YourAsk) => store.openYourAsk(x.host, x.id, "new", list);
  const msgAt = clock(it.message.at);
  // The ask as the first item of its chat (its own scroll, SessionTile's log); archived, the page.
  const body = (
    <div className="yaBody yaAsk" ref={setItemEl} aria-label="The ask">
      <p className="yaMeta">{itemHead(it, now)}</p>
      {edit === "reword" ? (
        <EditLine value={text} set={setText} onSave={() => act({ op: "reword", words: [text] })} onCancel={() => setEdit("")} label="Your words" />
      ) : (
        <h2 className="yaBig">"{it.words}"</h2>
      )}
      {edit === "doneWhen" ? (
        <EditLine value={text} set={setText} onSave={() => act({ op: "done_when", words: [text] })} onCancel={() => setEdit("")} label="Done when" />
      ) : (
        it.doneWhen && (
          <p className="yaMeta">
            done when: {it.doneWhen}
            {!it.archived && (
              <>
                {" · "}
                <button type="button" className="yaLink" onClick={() => start("doneWhen", it.doneWhen)}>
                  change
                </button>
              </>
            )}
          </p>
        )
      )}
      <p className="yaMeta">
        from your message{msgAt && " at " + msgAt}: "{it.message.text}"
        {!it.archived && (
          <>
            {" · "}
            <button type="button" className="yaLink" onClick={() => start("reword", it.words)}>
              re-word
            </button>
            {" · "}
            <button type="button" className="yaLink" onClick={() => start("split", it.words)}>
              split
            </button>
            {others.length > 0 && (
              <>
                {" · "}
                <button type="button" className="yaLink" onClick={() => start("merge")}>
                  merge
                </button>
              </>
            )}
            {" · "}
            <button type="button" className="yaLink" onClick={() => start("drop")}>
              drop
            </button>
          </>
        )}
      </p>
      {it.more.length > 0 && (
        <p className="yaMeta">
          refined by: {it.more.map((m) => `"${m.text}"`).join(" · ")}
        </p>
      )}
      {edit === "split" && (
        <div className="yaEdit">
          <textarea value={text} onChange={(e) => setText(e.target.value)} aria-label="One part per line" rows={3} />
          <span className="yaMeta">one part per line</span>
          <span className="yaFill" />
          <button type="button" className="yaQuiet" onClick={() => setEdit("")}>
            Cancel
          </button>
          <button type="button" className="primary" onClick={() => act({ op: "split", words: text.split("\n") })}>
            Split
          </button>
        </div>
      )}
      {edit === "merge" && (
        <div className="yaEdit yaCol">
          <span className="yaMeta">merge into:</span>
          {others.map((o) => (
            <button key={o.id} type="button" className="yaLink" onClick={() => act({ op: "merge", into: o.id }, () => store.openYourAsk(o.host, o.id, "new", keptList()))}>
              "{o.words}"
            </button>
          ))}
          <button type="button" className="yaQuiet" onClick={() => setEdit("")}>
            Cancel
          </button>
        </div>
      )}
      {edit === "drop" && (
        <div className="yaEdit">
          <input value={text} onChange={(e) => setText(e.target.value)} placeholder="Why, if you like" aria-label="Why you drop it" />
          <button type="button" className="yaQuiet" onClick={() => setEdit("")}>
            Cancel
          </button>
          <button type="button" className="primary" onClick={() => act({ op: "drop", note: text }, verdict)}>
            Drop
          </button>
        </div>
      )}
      {it.resolution && <p className="yaRes yaProse">{it.resolution}</p>}
      {it.suggestion && !it.archived && (
        <div className="yaSugg" aria-label="Suggested">
          <p className="yaMeta">suggested in its discussion{it.suggestion.why && ": " + it.suggestion.why}</p>
          {it.suggestion.words && <p className="yaSuggL">words: "{it.suggestion.words}"</p>}
          {it.suggestion.resolution && <p className="yaSuggL">answer: {it.suggestion.resolution}</p>}
          {it.suggestion.doneWhen && <p className="yaSuggL">done when: {it.suggestion.doneWhen}</p>}
          <div className="yaActs">
            <span className="yaFill" />
            <button type="button" className="yaQuiet" onClick={() => act({ op: "dismiss" })}>
              Dismiss
            </button>
            <button type="button" className="primary" onClick={() => act({ op: "apply" })} title="Make it the item's: its session is told">
              Apply
            </button>
          </div>
        </div>
      )}
      {it.sources.length > 0 && <p className="yaMeta">sources: {it.sources.join(" · ")}</p>}
      {it.evidence.length > 0 && <p className="yaMeta">evidence: {it.evidence.join(" · ")}</p>}
      {it.report && (
        <p className="yaRel">
          report:{" "}
          <button type="button" className="yaLink" onClick={() => openFile(host, it.report, { how: "tab" })}>
            {baseName(it.report)}
          </button>
        </p>
      )}
      {it.refused && <p className="yaMeta">{"refused: " + it.refused}</p>}
      {it.findings.map((f) => {
        const act = it.acts.findLast((a) => a.kind === "fix" && a.line === f.id);
        const fix = all.find((y) => y.host === host && (act?.ask ? y.id === act.ask : y.from === it.id && y.fixes === f.id));
        const w = fix && fixWords(fix);
        const aw = act && actWords(act);
        return (
          <div key={f.id} className="yaFinding">
            <p className="yaRel">{f.id + ": " + f.claim}</p>
            <p className="yaMeta">{"fix: " + f.fix + " · measure: " + f.measure}</p>
            {fix && w && (
              <p className="yaMeta">
                <button type="button" className="yaLink" onClick={() => open(fix)}>
                  {w.state}
                </button>
                {w.result && " · " + w.result}
              </p>
            )}
            {aw && <p className="yaMeta">{"the fix: " + aw}</p>}
            {f.seen && <p className="yaMeta">{"lesson " + f.lesson + ", found before: " + f.seen.claim + " (" + f.seen.item + " " + f.seen.finding + "); " + lessonWords(it.lessons.find((l) => l.finding === f.id))}</p>}
          </div>
        );
      })}
      {it.acts
        .filter((a) => a.line && a.kind !== "fix" && actWords(a)) // a refusal of the whole text is it.refused
        .map((a) => (
          <p key={a.approval + "/" + a.line} className="yaMeta">
            {(a.kind === "rule" ? "rule " + a.line : a.line + ". " + (a.text.split(" | ")[0] || a.kind)) + ": " + actWords(a)}
          </p>
        ))}
      {it.items.map((addr) => {
        const x = all.find((y) => y.host === host && "ask:" + y.id === addr);
        return (
          <p key={addr} className="yaRel">
            item:{" "}
            {x ? (
              <button type="button" className="yaLink" onClick={() => open(x)}>
                "{x.words}"
              </button>
            ) : (
              addr
            )}
            {x && <> · {x.kind} · {x.state}</>}
          </p>
        );
      })}
      {from && (
        <p className="yaRel">
          came from:{" "}
          <button type="button" className="yaLink" onClick={() => open(from)}>
            "{from.words}"
          </button>{" "}
          · {from.kind} · {from.state}
        </p>
      )}
      {ledTo.map((x) => (
        <p key={x.id} className="yaRel">
          led to:{" "}
          <button type="button" className="yaLink" onClick={() => open(x)}>
            "{x.words}"
          </button>{" "}
          · {[x.kind, x.state, workOn(x)].filter(Boolean).join(" · ")}
        </p>
      ))}
      {merged.map((x) => (
        <p key={x.id} className="yaRel">
          merged: "{x.words}"
        </p>
      ))}
      {into && (
        <p className="yaRel">
          merged into:{" "}
          <button type="button" className="yaLink" onClick={() => open(into)}>
            "{into.words}"
          </button>
        </p>
      )}
      {it.untold && <p className="yaMeta">{it.untold}</p>}
      {err && <p className="yaErr">{err}</p>}
      <div className="yaActs">
        <span className="yaFill" />
        {(it.archived || met(it)) && (
          <button type="button" className="yaQuiet" onClick={() => act({ op: "reopen" }, verdict)} title="Open it again: its agent is told and works it again">
            Reopen
          </button>
        )}
        {!it.archived && met(it) && (
          <button type="button" className="primary" onClick={() => act({ op: "accept" }, verdict)} title="It is answered or done as you wanted: archive it">
            Accept
          </button>
        )}
      </div>
    </div>
  );
  return (
    <div className={"pane yaWin yaItem" + (it.archived ? "" : " yaChat")} aria-label="Your ask">
      <div className="yaBar">
        {backBtn}
        {away && itemEl ? (
          <button type="button" className="yaTitle yaClip yaNow" onClick={() => toItem(itemEl, "smooth")} title="Back to the ask">
            "{it.words}"
          </button>
        ) : (
          <span className="yaTitle yaClip">{sessionLabel(it)}</span>
        )}
        <span className="yaFill" />
        <button type="button" className="yaLink" onClick={() => openAsker(host, { ...it.open, name: it.name }, st.phone ? "tab" : "new")}>
          Open the chat
        </button>
      </div>
      {it.archived ? body : <AskDiscussion it={it} onAgent={setDisc} head={body} />}
    </div>
  );
}

/** The ask's discussion: a sub-agent of the session it was heard in, keyed by the ask, started by the person's first message. */
function AskDiscussion({ it, onAgent, head }: { it: YourAsk; onAgent: (key: string | undefined) => void; head: React.ReactNode }) {
  const [parent] = useState(() => {
    const key = sessionKey(it.host, it.open.agent, it.open.sessionId);
    if (!store.get().sessions[key]) store.attachSession(it.host, it.open.agent, it.open.sessionId, it.open.cwd);
    return key;
  });
  return (
    <div className="yaDisc">
      <ItemDiscussion host={it.host} s={it.open} parent={parent} of={{ yours: it.id }} about="your ask" title="Discuss, refine or correct this ask" onAgent={onAgent} head={head} />
    </div>
  );
}

function EditLine({ value, set, onSave, onCancel, label }: { value: string; set: (s: string) => void; onSave: () => void; onCancel: () => void; label: string }) {
  return (
    <div className="yaEdit">
      <input
        value={value}
        onChange={(e) => set(e.target.value)}
        aria-label={label}
        autoFocus
        onKeyDown={(e) => {
          if (e.key === "Enter") onSave();
          if (e.key === "Escape") onCancel();
        }}
      />
      <button type="button" className="yaQuiet" onClick={onCancel}>
        Cancel
      </button>
      <button type="button" className="primary" onClick={onSave}>
        Save
      </button>
    </div>
  );
}

