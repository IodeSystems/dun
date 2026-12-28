// One tool call in a window of its own (docs/dun-acp.md "Tool calls"; Carl
// 2026-12-17: "we should be able to open a toolcall in a window"): its
// name and title, status and timing, its whole input and output (any diff
// unfolded), and the ACP updates that made it, folded. A call with a live
// ask has the ask's card here, answerable; one that runs with none (an
// ask_user whose question no desk holds) says which state it is in and
// offers the move: Ask again (dun still waits on it: its question raised
// again), End call, or, for an agent that asks in its own interface, Stop
// turn (Carl 2026-12-18). A call its turn left running, ended by the
// bridge (internal/acp orphans.go), says so in its status. The header
// links back to the window of the session (or sub-agent) that made it. A
// running call can be ended alone (End call, when the agent offers
// _dun/tool/end): the model reads an error result with the reason and the
// turn goes on. A command reads one argument a line (argfmt.ts), other
// input as pretty JSON; the output whole, its exit line apart; each with
// Copy. A background job opens here too (JobView.tsx): its command, its
// output, Kill.

import { useState, type ReactNode } from "react";
import { acpRow } from "./acprows";
import { sessionKey, setToolTitle } from "../hosts";
import * as store from "../store";
import type { Ask, ToolCall } from "../session";
import { FormCard } from "../forms/FormCard";
import { AskCard, PermissionCard } from "../plans/AskCard";
import { AskLayer } from "../asklayer";
import { liveAskOf, usePlans, type PlanAsk } from "../plans/plans";
import { durText, failText, isFailed, isRunning, kindOf } from "./groups";
import { useTick } from "./Think";
import { commandOf, kindLabel, readPath, statusLabel, ToolParts } from "./ToolCard";
import { commandExtras, commandShown, exitTrailer, streamsOf } from "./argfmt";
import { JobView } from "./JobView";
import { MakerLink } from "./maker";
import "./toolwin.css";

type ToolWinProps = Extract<store.Win, { kind: "tool" }>;

setToolTitle((w) => {
  const s = store.get().sessions[sessionKey(w.host, w.agent, w.sessionId)];
  if (w.job) return s?.jobs?.find((j) => j.id === w.job!.id && j.owner === w.job!.owner)?.cmd ?? `Job #${w.job.id}`;
  return s?.tools[w.call]?.title;
});

/** The tool call a request (session/request_permission, elicitation/create) is about, if it names one. */
export function askCallOf(r: { method: string; params: any } | undefined): string | undefined {
  if (!r) return undefined;
  const id = r.method === "elicitation/create" ? r.params?.toolCallId : r.params?.toolCall?.toolCallId;
  return typeof id === "string" && id ? id : undefined;
}

/** Whether t asks the person: dun's ask_user, or a bash call that is a lone `dunctl ask` (a reload's log names it exec). */
export const asksPerson = (t: Pick<ToolCall, "name" | "kind" | "rawInput">) => {
  if (t.name === "ask_user") return true;
  const c = commandOf(t)?.trim();
  return !!c && /^(\S*\/)?dunctl\s+ask(\s|$)/.test(c);
};

/** What the window says of a running ask with no question open, by why: dun may still wait on it (Ask again); */
export const NOT_ON_DESK = "This question is not open on the desk.";
/** dun is not asking it (Ask again was refused, or this dun cannot ask again: End call ends it); */
export const NO_QUESTION = "dun is not asking this question now.";
/** the agent's process stopped (its session's window brings it back); */
export const AGENT_GONE = "The agent's process stopped: opening its session starts it again, and the question comes back.";
/** an agent that is not dun asks in its own interface. */
export const OWN_UI = "This agent asks in its own interface: the desk cannot answer it.";

/** Whether the bridge ended the call because its turn ended without it (internal/acp orphans.go: _meta.dun.ended "turn"). */
export function endedWithTurn(t: Pick<ToolCall, "status" | "raw">): boolean {
  if (isRunning(t)) return false;
  const last = [...(t.raw ?? [])].reverse().find((u: any) => u?.status);
  return (last as any)?._meta?.dun?.ended === "turn";
}

/** Copies text; says so for a moment. */
export function CopyText({ text, what }: { text: string; what: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="twCopy"
      title={"Copy the " + what}
      onClick={() =>
        void navigator.clipboard?.writeText(text).then(
          () => {
            setDone(true);
            setTimeout(() => setDone(false), 1500);
          },
          () => store.toast("Copy failed: select the text and copy it"),
        )
      }
    >
      {done ? "Copied" : "Copy"}
    </button>
  );
}

const sec = (name: string, copy?: ReactNode) => (
  <div className="twSec">
    <span>{name}</span>
    {copy}
  </div>
);

const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

/** The tool window: a call of the session, or one of its background jobs (JobView.tsx). */
export function ToolWin({ win }: { win: ToolWinProps }) {
  return win.job ? <JobView win={win} job={win.job} /> : <CallWin win={win} />;
}

function CallWin({ win }: { win: ToolWinProps }) {
  const skey = sessionKey(win.host, win.agent, win.sessionId);
  const st = store.useStore((x) => x);
  const s = st.sessions[skey];
  const t = s?.tools[win.call];
  const plans = usePlans(st);
  const running = !!t && isRunning(t);
  useTick(running && t?.started !== undefined);
  const [raw, setRaw] = useState(false);
  const [reason, setReason] = useState("");
  const [ending, setEnding] = useState(false);
  const [asking, setAsking] = useState(false);
  const [refused, setRefused] = useState("");
  if (!s || !t) return <div className="pane toolWin muted">This call is not in the session's log on this desk.</div>;

  // Its live ask: this desk's copy of the request, else the gateway's (Waiting on you).
  const mine: Ask | undefined = askCallOf(s.ask) === t.id ? s.ask : undefined;
  const theirs: PlanAsk | undefined = mine ? undefined : plans.asks.find((a) => a.live && a.host === s.host && a.sessionId === s.id && askCallOf(a.live) === t.id);
  const live = !!mine || !!theirs;

  const cmd = commandOf(t);
  const bad = isFailed(t);
  const stat = endedWithTurn(t) ? "✕ turn ended" : bad ? "✕ " + failText(t) : statusLabel(t.status);
  const ms = t.started !== undefined ? (t.ended ?? (running ? Date.now() : undefined)) : undefined;
  const took = t.started !== undefined && ms !== undefined ? durText(ms - t.started) : "";
  const k = kindOf(t);
  const canEnd = running && !!store.toolEndOf(skey);
  // Why a running ask has no question here, and the move.
  const isDun = !!store.toolEndOf(skey) || !!store.askAgainOf(skey);
  const noAsk = !running || live || !asksPerson(t) ? null : !s.connected || s.ended ? AGENT_GONE : !isDun ? OWN_UI : store.askAgainOf(skey) && !refused ? NOT_ON_DESK : refused || NO_QUESTION;
  const again = async () => {
    setAsking(true);
    const why = await store.askAgain(skey, t.id);
    setAsking(false);
    if (why) setRefused(why);
  };
  const end = async () => {
    setEnding(true);
    await store.endToolCall(skey, t.id, reason);
    setEnding(false);
  };

  // The input as text (what Copy takes) and as shown.
  const inputText = cmd ?? (t.rawInput !== undefined ? JSON.stringify(t.rawInput, null, 2) : "");
  const extras = cmd ? commandExtras(t.rawInput) : [];
  // The output: the agent's two streams when it keeps them apart, else its text, the exit line apart.
  const streams = streamsOf(t.raw);
  const texts = t.content.filter((p) => p.type === "text") as { type: "text"; text: string }[];
  const lastText = texts.length ? texts[texts.length - 1] : undefined;
  const trailer = lastText ? exitTrailer(lastText.text) : null;
  const parts = trailer ? t.content.map((p) => (p === lastText ? { ...p, text: trailer.text } : p)) : t.content;
  const exit = t.exit !== undefined ? String(t.exit) : trailer?.exit;
  const outputText = streams ? [streams.stdout, streams.stderr].filter(Boolean).join("\n") : texts.map((p) => p.text).join("\n");
  return (
    <div className="pane toolWin">
      <div className="twHead">
        <span className={"tkind " + k}>{kindLabel[k] ?? k}</span>
        {t.name && <span className="twName mono">{t.name}</span>}
        <span className="twTitle">{t.title}</span>
        <MakerLink win={win} />
      </div>
      <div className="twMeta">
        <span className={"tstat " + (bad ? "failed" : t.status)}>{stat}</span>
        {t.started !== undefined && <span>started {clock(t.started)}</span>}
        {took && <span>{running ? "for " + took : took}</span>}
      </div>

      {/* A tool's permission is a base control: when the ask card fails, the plain one answers it (asklayer.tsx). */}
      {mine &&
        (mine.method === "elicitation/create" ? (
          <FormCard key={mine.rid} ask={mine} agent={s.agent} where={`${s.agent} @ ${s.host}`} />
        ) : (
          <AskLayer key={mine.rid} where="tool: the live request" fallback={<PermissionCard ask={mine} cwd={s.cwd} host={s.host} skey={skey} />}>
            {() => <AskCard a={liveAskOf(s, mine)} ask={mine} chat />}
          </AskLayer>
        ))}
      {theirs && (
        <AskLayer where="tool: its ask">
          <AskCard a={theirs} chat />
        </AskLayer>
      )}
      {noAsk && (
        <div className="twNoAsk">
          <span>{noAsk}</span>
          {noAsk === NOT_ON_DESK ? (
            <button type="button" className="primary twStop" disabled={asking} title="Ask it on the desk again: dun still waits on it" onClick={() => void again()}>
              Ask again
            </button>
          ) : (
            noAsk !== AGENT_GONE &&
            !canEnd &&
            s.working &&
            !s.ended && (
              <button type="button" className="twStop" title="Stop the turn" disabled={s.stopping} onClick={() => store.cancel(skey)}>
                Stop turn
              </button>
            )
          )}
        </div>
      )}

      {canEnd && (
        <div className="twEnd">
          <input className="twReason" type="text" value={reason} maxLength={200} placeholder="Reason (optional)" aria-label="Why the call is ended" onChange={(e) => setReason(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !ending && void end()} />
          <button type="button" className="primary" disabled={ending} title="End this call only: the model is told it failed, with your reason, and goes on" onClick={() => void end()}>
            End call
          </button>
        </div>
      )}

      {sec("Input", inputText && <CopyText text={inputText} what="input" />)}
      {cmd ? <pre className="twPre mono">$ {commandShown(cmd)}</pre> : t.rawInput !== undefined ? <pre className="twPre mono">{inputText}</pre> : <div className="muted">None.</div>}
      {extras.length > 0 && (
        <div className="twMeta">
          {extras.map(([k, v]) => (
            <span key={k}>
              {k} <span className="mono">{v}</span>
            </span>
          ))}
        </div>
      )}

      {sec("Output", outputText && <CopyText text={outputText} what="output" />)}
      {streams ? (
        <>
          {streams.stdout && <pre className="twPre twOut mono">{streams.stdout.replace(/\n+$/, "")}</pre>}
          {streams.stderr && (
            <>
              <div className="twSub">stderr</div>
              <pre className="twPre twOut twErr mono">{streams.stderr.replace(/\n+$/, "")}</pre>
            </>
          )}
          {!streams.stdout && !streams.stderr && <div className="muted">None.</div>}
        </>
      ) : parts.some((p) => p.type !== "text" || p.text.trim()) ? (
        <ToolParts parts={parts} cwd={s.cwd} host={s.workspace} shown={[t.title, cmd ?? ""]} path={readPath(t, s.cwd)} whole />
      ) : (
        <div className="muted">{running ? "None yet." : "None."}</div>
      )}
      {exit !== undefined && <div className={"twExit" + (exit === "0" ? "" : " bad")}>exit {exit}</div>}

      <button type="button" className="twRawBtn" aria-expanded={raw} onClick={() => setRaw(!raw)}>
        <span className="tchev" aria-hidden="true">
          {raw ? "▾" : "▸"}
        </span>
        ACP updates ({t.raw?.length ?? 0})
      </button>
      {raw && <AcpRows updates={t.raw ?? []} />}
    </div>
  );
}

/** The ACP updates, one row each (acprows.ts): what it is and what it set; a row opens its JSON. */
function AcpRows({ updates }: { updates: any[] }) {
  const [open, setOpen] = useState<number | null>(null);
  if (!updates.length) return <div className="muted">None kept.</div>;
  return (
    <ol className="twAcp" aria-label="ACP updates">
      {updates.map((u, i) => {
        const r = acpRow(u);
        return (
          <li key={i}>
            <button type="button" className="twAcpRow" aria-expanded={open === i} onClick={() => setOpen(open === i ? null : i)}>
              <span className="twAcpN">{i + 1}</span>
              <span className="twAcpWhat">{r.what}</span>
              <span className="twAcpParts">{r.parts.join(" · ")}</span>
            </button>
            {open === i && <pre className="twPre twRaw mono">{JSON.stringify(u, null, 2)}</pre>}
          </li>
        );
      })}
    </ol>
  );
}
