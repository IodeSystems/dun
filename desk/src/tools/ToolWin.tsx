// One tool call in a window of its own (docs/dun-acp.md "Tool calls"; Carl
// 2026-12-17: "we should be able to open a toolcall in a window"): its
// name and title, status and timing, its whole input and output (any diff
// unfolded), and the ACP updates that made it, folded. A call with a live
// ask has the ask's card here, answerable; one that runs with none (an
// ask_user whose question no desk holds) says so, with Stop turn.

import { useState } from "react";
import { sessionKey, setToolTitle } from "../hosts";
import * as store from "../store";
import type { Ask, ToolCall } from "../session";
import { FormCard } from "../forms/FormCard";
import { AskCard } from "../plans/AskCard";
import { liveAskOf, usePlans, type PlanAsk } from "../plans/plans";
import { durText, failText, isFailed, isRunning, kindOf } from "./groups";
import { useTick } from "./Think";
import { commandOf, kindLabel, readPath, statusLabel, ToolParts } from "./ToolCard";
import "./toolwin.css";

type ToolWinProps = Extract<store.Win, { kind: "tool" }>;

setToolTitle((w) => store.get().sessions[sessionKey(w.host, w.agent, w.sessionId)]?.tools[w.call]?.title);

/** The tool call a request (session/request_permission, elicitation/create) is about, if it names one. */
export function askCallOf(r: { method: string; params: any } | undefined): string | undefined {
  if (!r) return undefined;
  const id = r.method === "elicitation/create" ? r.params?.toolCallId : r.params?.toolCall?.toolCallId;
  return typeof id === "string" && id ? id : undefined;
}

/** Whether t asks the person: dun's ask_user (or a call a question is open on). */
export const asksPerson = (t: Pick<ToolCall, "name">) => t.name === "ask_user";

/** What the window says of a running ask with no question open. */
export const NO_QUESTION = "No question is open for this call: the agent is not waiting on an answer from the desk.";

const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

export function ToolWin({ win }: { win: ToolWinProps }) {
  const skey = sessionKey(win.host, win.agent, win.sessionId);
  const st = store.useStore((x) => x);
  const s = st.sessions[skey];
  const t = s?.tools[win.call];
  const plans = usePlans(st);
  const running = !!t && isRunning(t);
  useTick(running && t?.started !== undefined);
  const [raw, setRaw] = useState(false);
  if (!s || !t) return <div className="pane toolWin muted">This call is not in the session's log on this desk.</div>;

  // Its live ask: this desk's copy of the request, else the gateway's (Waiting on you).
  const mine: Ask | undefined = askCallOf(s.ask) === t.id ? s.ask : undefined;
  const theirs: PlanAsk | undefined = mine ? undefined : plans.asks.find((a) => a.live && a.host === s.host && a.sessionId === s.id && askCallOf(a.live) === t.id);
  const live = !!mine || !!theirs;

  const cmd = commandOf(t);
  const bad = isFailed(t);
  const stat = bad ? "✕ " + failText(t) : statusLabel(t.status);
  const ms = t.started !== undefined ? (t.ended ?? (running ? Date.now() : undefined)) : undefined;
  const took = t.started !== undefined && ms !== undefined ? durText(ms - t.started) : "";
  const k = kindOf(t);
  return (
    <div className="pane toolWin">
      <div className="twHead">
        <span className={"tkind " + k}>{kindLabel[k] ?? k}</span>
        {t.name && <span className="twName mono">{t.name}</span>}
        <span className="twTitle">{t.title}</span>
      </div>
      <div className="twMeta">
        <span className={"tstat " + (bad ? "failed" : t.status)}>{stat}</span>
        {t.started !== undefined && <span>started {clock(t.started)}</span>}
        {took && <span>{running ? "for " + took : took}</span>}
      </div>

      {mine && (mine.method === "elicitation/create" ? <FormCard key={mine.rid} ask={mine} agent={s.agent} where={`${s.agent} @ ${s.host}`} /> : <AskCard key={mine.rid} a={liveAskOf(s, mine)} ask={mine} chat />)}
      {theirs && <AskCard a={theirs} chat />}
      {running && !live && asksPerson(t) && (
        <div className="twNoAsk">
          <span>{NO_QUESTION}</span>
          {s.working && !s.ended && (
            <button type="button" className="twStop" title="Stop the turn" disabled={s.stopping} onClick={() => store.cancel(skey)}>
              Stop turn
            </button>
          )}
        </div>
      )}

      <div className="twSec">Input</div>
      {cmd ? <pre className="twPre mono">$ {cmd}</pre> : t.rawInput !== undefined ? <pre className="twPre mono">{JSON.stringify(t.rawInput, null, 2)}</pre> : <div className="muted">None.</div>}

      <div className="twSec">Output</div>
      {t.content.length > 0 ? <ToolParts parts={t.content} cwd={s.cwd} host={s.workspace} shown={[t.title, cmd ?? ""]} path={readPath(t, s.cwd)} whole /> : <div className="muted">{running ? "None yet." : "None."}</div>}

      <button type="button" className="twRawBtn" aria-expanded={raw} onClick={() => setRaw(!raw)}>
        <span className="tchev" aria-hidden="true">
          {raw ? "▾" : "▸"}
        </span>
        ACP updates ({t.raw?.length ?? 0})
      </button>
      {raw && <pre className="twPre twRaw mono">{(t.raw ?? []).map((u) => JSON.stringify(u, null, 2)).join("\n\n")}</pre>}
    </div>
  );
}
