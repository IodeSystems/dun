// The one ask card (docs/decisions.md "One ask"; plans.ts): an ask of any
// kind, wherever it shows, in the asking session's chat, the Asks, a
// plan's view and the Proposals. One header (it opens the ask full screen),
// the kind's content, and the answer:
// - a live permission (an agent's request to allow: a tool, a file, a
//   loop's gate): what it asks for (the command, the edit as a diff) and
//   its options as one choice list, the narrowest allow first and
//   highlighted, the refusals muted, and "Reject, and tell the agent…";
// - a live form (an agent's question): the form (forms/FormCard.tsx);
// - a proposal: its artifacts, its use and why (ProposalDoc);
// - choose, approve, clarify: the question and the document or images,
//   then the answer bar (AskAnswerBar).
// A live ask answers its request: in the chat by the request itself, from
// anywhere else by POST /plans/answer with the same result. Either way the
// first answer is the one, and the others are withdrawn.

import { openCard } from "./ChatAsks";
import { useState } from "react";
import { DocumentPane } from "../artifact/DocumentPane";
import { FormCard } from "../forms/FormCard";
import { ChoiceList } from "../forms/ChoiceList";
import { sessionKey } from "../hosts";
import { toolPart, type Ask, type ToolPart } from "../session";
import * as drafts from "../drafts";
import * as store from "../store";
import { commandOf, ToolParts } from "../tools/ToolCard";
import { askHead, useShownCopy } from "./askcopy";
import { AskAnswerBar } from "./AskAnswerBar";
import { OpenInWindow, ProposalDoc } from "./ProposalDoc";
import { answerAsk, isProposal, picksImages, type PlanAsk, type PlanSession } from "./plans";
import { askKey } from "./waitqueue";

/** Opens the session that asked: its chat (the desk's window when it holds it, else a session/load of it on its host). */
export function openAsker(host: string, s: PlanSession, how: "new" | "tab" = "new") {
  const key = sessionKey(host, s.agent, s.sessionId);
  if (store.get().sessions[key]) store.reopenSession(key, how);
  else store.resumeSession(host, s.agent, s.sessionId, s.cwd, how);
}

/** A live ask as the request its content answers: the chat's own (ask), else one that answers through the gateway's route. */
function requestOf(a: PlanAsk, ask?: Ask): Ask {
  if (ask) return ask;
  return { method: a.live!.method, params: a.live!.params, rid: a.id, answer: (result) => void answerAsk(a.host, { id: a.id, result }, a).catch(() => {}) };
}

export function AskCard({ a, ask, chat, bare }: { a: PlanAsk; /** The chat's request, for a live ask shown in its session. */ ask?: Ask; /** Shown in the asking session's chat: no Discuss (it is here). */ chat?: boolean; /** Under a view that says the ask already (Waiting on you's item): no header, no question, only what answers it. */ bare?: boolean }) {
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const [items, setItems] = useState<number[] | undefined>(() => a.review?.items.map((i) => i.n));
  const skey = sessionKey(a.host, a.agent, a.sessionId);
  const phone = store.useStore((s) => s.phone);
  const { copy, unread, read } = useShownCopy(a.live ? undefined : a);
  if (a.live) {
    const r = requestOf(a, ask);
    if (r.method === "elicitation/create") return <FormCard key={r.rid} ask={r} agent={a.agent} where={askHead(a)} />;
    return <PermissionCard ask={r} cwd={a.cwd} host={a.host} skey={skey} asker={a} />;
  }
  const head = askHead(a);

  const how = () => (store.get().phone ? "tab" : "new");
  // A review's discussion is its card's (ChatAsks.tsx openCard, the Full Ask View: Discussion.tsx).
  const discuss = chat ? undefined : a.review ? () => openCard(askKey(a), how()) : () => openAsker(a.host, a, how());
  const pickItem = (n: number, on: boolean) => setItems((v) => (on ? [...new Set([...(v ?? []), n])].sort((x, y) => x - y) : (v ?? []).filter((x) => x !== n)));
  return (
    <section className={"plAsk" + (said ? " done" : "")} aria-label={head}>
      {!bare && (
        <button type="button" className="plAskHead" onClick={() => store.openAskFull(a.host, a.id)} title="Open it full screen">
          {head}
        </button>
      )}
      {!said &&
        (isProposal(a) ? (
          <ProposalDoc a={a} picked={a.review ? items : undefined} onPick={a.review ? pickItem : undefined} />
        ) : (
          <>
            {!bare && <p className="plQ">
              {a.question}
              {copy && copy.kind !== "images" && !phone && <OpenInWindow onOpen={() => store.openArtifact(a.host, a.id, -1, copy.name || "Document")} />}
            </p>}
            {copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={picksImages(a) ? setPick : undefined} onRead={read} />}
          </>
        ))}
      {a.to ? (
        <p className="plWaitOn">Waiting on {a.toName || a.to}{a.toWhy ? ": " + a.toWhy : ""}</p>
      ) : (
        <AskAnswerBar a={a} pick={pick} items={items} onSent={setSaid} onDiscuss={discuss} unread={unread} />
      )}
    </section>
  );
}

// Permission options as a choice list (forms/ChoiceList.tsx): the
// narrowest allow first and highlighted, then the broader allow, then the
// refusals in muted text, and last "Reject, and tell the agent…", which
// rejects and sends the words as the next message.
const order: Record<string, number> = { allow_once: 0, allow_always: 1, reject_once: 2, reject_always: 3 };

/** A permission's options in the list's order. */
export function permissionOrder<T extends { kind: string }>(opts: T[]): T[] {
  return [...opts].sort((a, b) => (order[a.kind] ?? 1.5) - (order[b.kind] ?? 1.5));
}

/** A live permission's content and answer (an approve ask). */
export function PermissionCard({ ask, cwd, host, skey, asker }: { ask: Ask; cwd: string; host: string; skey: string; /** The asking session, when the card is not in its chat. */ asker?: PlanSession }) {
  const p = ask.params;
  const opts: { optionId: string; name: string; kind: string }[] = permissionOrder(p.options ?? []);
  const title = p.toolCall?.title ?? "The agent asks";
  const cmd = commandOf({ kind: p.toolCall?.kind, rawInput: p.toolCall?.rawInput });
  const [words, setWords] = useState("");
  const answer = (o: { optionId: string; name: string; kind: string }) => {
    store.noteAnswered(skey, { kind: "answered", question: title, answer: o.name, no: o.kind.startsWith("reject"), detail: cmd ? "$ " + cmd : undefined });
    ask.answer({ outcome: { outcome: "selected", optionId: o.optionId } });
  };
  const reject = opts.find((o) => o.kind === "reject_once") ?? opts.find((o) => o.kind.startsWith("reject"));
  return (
    <ChoiceList
      label="The agent asks"
      question={title}
      context={
        <>
          {/* What is asked for: the edit as a diff, the command, its text. */}
          {cmd && <div className="tcmd mono">$ {cmd}</div>}
          <ToolParts parts={(p.toolCall?.content ?? []).map(toolPart).filter((x: ToolPart | null): x is ToolPart => !!x)} cwd={cwd} host={host} />
        </>
      }
      choices={opts.map((o) => ({ id: o.optionId, label: o.name, muted: o.kind.startsWith("reject") }))}
      onPick={(id) => {
        const o = opts.find((x) => x.optionId === id);
        if (o) answer(o);
      }}
      autoFocus={!document.activeElement || document.activeElement === document.body}
      text={
        reject
          ? {
              label: "Reject, and tell the agent…",
              row: true,
              value: words,
              onChange: setWords,
              onSubmit: (t) => {
                answer(reject);
                if (store.get().sessions[skey] || !asker) store.send(skey, t); // the next message: queued for the turn, or sent
                else {
                  // Answered from the Asks: the words wait in the asking session's composer.
                  drafts.setDraft(skey, t);
                  openAsker(host, asker);
                }
              },
            }
          : undefined
      }
    />
  );
}
