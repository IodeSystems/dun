// One of your asks (Carl's mockup AskItem): the words, the message they
// came from with re-word, split, merge and drop, the done when, the
// condensed resolution with its sources and evidence, what it led to and
// came from; Reopen, and Accept as the primary action on the right.
// Accept, drop and reopen are the person's alone: they go by the host's
// route, never through an agent. Discuss on an item is not built yet
// (docs/asks.md "As built": the discussion machinery is keyed by plan
// steps).

import { useState } from "react";
import * as store from "../store";
import { openAsker } from "../plans/AskCard";
import { actOn, ago, clock, met, sessionLabel, stateAt, useYours, workOn, type YourAsk } from "./yourasks";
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

export function AskItemView({ host, id }: { host: string; id: string }) {
  const st = store.useStore((s) => s);
  const all = useYours(st);
  const it = all.find((x) => x.host === host && x.id === id);
  const [edit, setEdit] = useState<Edit>("");
  const [text, setText] = useState("");
  const [err, setErr] = useState("");
  if (!it) return <div className="pane yaWin muted">This ask is not on its host, or the host has not said yet.</div>;
  const now = Date.now();
  const ledTo = all.filter((x) => x.host === host && x.from === it.id);
  const from = it.from ? all.find((x) => x.host === host && x.id === it.from) : undefined;
  const merged = all.filter((x) => x.host === host && it.merged.includes(x.id));
  const into = it.into ? all.find((x) => x.host === host && x.id === it.into) : undefined;
  const others = all.filter((x) => x.host === host && x.session === it.session && !x.archived && x.id !== it.id);
  const act = (body: Parameters<typeof actOn>[1], after?: () => void) => {
    setErr("");
    void actOn(host, { ...body, item: it.id })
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
  const open = (x: YourAsk) => store.openYourAsk(x.host, x.id);
  const msgAt = clock(it.message.at);
  return (
    <div className="pane yaWin yaItem" aria-label="Your ask">
      <div className="yaBar">
        <button type="button" className="yaQuiet" onClick={() => store.openYourAsks(it.archived ? "archived" : "open")}>
          Your asks
        </button>
        <span className="yaTitle">{sessionLabel(it)}</span>
        <span className="yaFill" />
        <button type="button" className="yaLink" onClick={() => openAsker(host, { ...it.open, name: it.name }, st.phone ? "tab" : "new")}>
          Open the chat
        </button>
      </div>
      <div className="yaBody">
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
              <button key={o.id} type="button" className="yaLink" onClick={() => act({ op: "merge", into: o.id }, () => open(o))}>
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
            <button type="button" className="primary" onClick={() => act({ op: "drop", note: text })}>
              Drop
            </button>
          </div>
        )}
        {it.resolution && <p className="yaRes yaProse">{it.resolution}</p>}
        {it.sources.length > 0 && <p className="yaMeta">sources: {it.sources.join(" · ")}</p>}
        {it.evidence.length > 0 && <p className="yaMeta">evidence: {it.evidence.join(" · ")}</p>}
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
        {err && <p className="yaErr">{err}</p>}
        <span className="yaFill" />
        <div className="yaActs">
          <span className="yaFill" />
          {(it.archived || met(it)) && (
            <button type="button" className="yaQuiet" onClick={() => act({ op: "reopen" })} title="Open it again: its agent is told and works it again">
              Reopen
            </button>
          )}
          {!it.archived && met(it) && (
            <button type="button" className="primary" onClick={() => act({ op: "accept" })} title="It is answered or done as you wanted: archive it">
              Accept
            </button>
          )}
        </div>
      </div>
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
