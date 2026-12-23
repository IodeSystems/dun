// A test's host records (proto.Record), as dund would derive them, so a
// test draws asks the way the view does (asks.ts asksFromModels) and not
// from a derivation of the desk's own (there is none: internal/hostmodel).
// Bodies are the wire's: snake case, as /model sends them.

import type { Ask, Context } from "../asks/model";
import { asksFromModels } from "./asks";
import { applyAnswer, type Rec } from "./store";

const you = { kind: "person", id: "you" };
const agent = (id: string) => ({ kind: "agent", id });

/** A chat record: its body's fields (title, words, last, parent, plan, light…) as given; ask: its AskView, a root's. */
export function chatRec(id: string, cwd: string, body: Record<string, any> = {}, x: Partial<Rec> = {}): Rec {
  return {
    id,
    type: "chat",
    version: 1,
    owner: you,
    by: agent(id),
    at: "2026-12-21T10:00:00Z",
    body: { cwd, agent: "dun", light: { run: "idle" }, updated: "2026-12-21T10:00:00Z", ...body },
    ...x,
  };
}

/** A plan artifact of chat: its steps and the rest of its source (proto.OpenPlan, snake case). */
export function planRec(chat: string, cwd: string, steps: any[], source: Record<string, any> = {}, finished = false): Rec {
  return {
    id: "plan:" + chat,
    type: "artifact",
    kind: "plan",
    version: 1,
    owner: agent(chat),
    by: agent(chat),
    at: "2026-12-21T10:00:00Z",
    body: { chat, finished, source: { session: chat, workspace: cwd, goal: "", closed: 0, total: steps.length, asks: 0, steps, ...source } },
  };
}

/** A question artifact carrying its step ask (proto.StepAsk, snake case). */
export function questionRec(ask: Record<string, any>): Rec {
  return {
    id: "q:" + ask.id,
    type: "artifact",
    kind: "question",
    version: 1,
    owner: agent(ask.session),
    by: agent(ask.session),
    at: "2026-12-21T10:00:00Z",
    body: { title: ask.question ?? "", state: ask.status ? "decided" : "open", asking: { chat: ask.session }, ask },
  };
}

/** The asks host's records draw, as the view lists them. */
export function asksOfRecs(contexts: Context[], recs: Rec[], host = contexts[0]?.host ?? ""): Ask[] {
  return asksFromModels(contexts, { [host]: applyAnswer(undefined, { epoch: "e1", seq: 1, snapshot: true, records: recs }).model! });
}
