// The plan as one card in the chat (docs/asks.md "The plan is one card in
// the chat"; docs/graphs/plan-card.yaml increment 2; Carl 2026-12-30: "by
// god, the plan viewer on the composer sucks"). Drawn as an ask's card is:
// condensed, its head and the nodes that wait on the person, each with its
// ask's card under it; expanded in place, every open node, its state word
// on the right, its worker folded under its title ("worked by sub-agent 2
// · show work"); done and dropped nodes one quiet count line at the end.
// A sub-agent is never a row (docs/product.md "The person works with plan
// nodes, asks, proposals and watches").

import { useMemo, useState, type ReactNode } from "react";
import { askSafe } from "../asklayer";
import { asksByChat } from "../nav/askrows";
import { useModels } from "../model/store";
import type { Item, PlanEntry, ToolCall } from "../session";
import * as store from "../store";
import type { ChatAskLine } from "./ChatAsks";
import { isClosed, lineOnRow, nodeOfChat, planHead, rowsOfEntries, rowsOfModel, type PlanRow, type PlanRows } from "./plancard";
import { openNode } from "./stepask";
import "./plans.css";

/** Chat skey's plan rows: the host's model's when it has the chat's plan, else its plan entries (the ask layer absent, or another agent). */
export function usePlanRows(skey: string, entries: PlanEntry[]): PlanRows | undefined {
  const hosts = store.useStore((s) => s.hosts);
  const host = skey.slice(0, skey.indexOf("/"));
  const id = skey.slice(skey.lastIndexOf("/") + 1);
  const models = useModels(hosts.some((h) => h.name === host && h.reachable) ? [host] : []);
  const byChat = useMemo(() => askSafe("plan card: the asks", () => asksByChat(models), undefined), [models]);
  return useMemo(() => {
    const fromModel = byChat
      ? askSafe(
          "plan card: the model's plan",
          () => {
            const at = nodeOfChat(byChat, host, id);
            return at ? rowsOfModel(at.me, at.tree, byChat) : undefined;
          },
          undefined,
        )
      : undefined;
    if (fromModel) return fromModel;
    return entries.length > 0 ? rowsOfEntries(entries, id) : undefined;
  }, [byChat, entries, host, id]);
}

// Where each chat's plan card goes when no call in its log made the plan: the log's length when this page first saw the plan.
const planSeen = new Map<string, number>();
export const resetPlanCardForTest = () => planSeen.clear();

/**
 * The plan card's anchor in chat skey (before log item n): after the log's
 * first call that made or changed a plan (askcall.ts changesPlans), else
 * where this page first saw the plan. At the place the plan was made, not
 * its last change: the card does not move under the reader.
 */
export function planAnchor(skey: string, items: Item[], tools: Record<string, ToolCall>, changes: (t: ToolCall | undefined) => boolean): number {
  const i = items.findIndex((it) => it.kind === "tool" && changes(tools[it.id]));
  if (i >= 0) return i + 1;
  let at = planSeen.get(skey);
  if (at === undefined && items.length > 0) planSeen.set(skey, (at = items.length));
  return at ?? Infinity;
}

/** Opens a node's worker's chat: its node as the model gives it, else by its id. */
function openWorker(host: string, w: NonNullable<PlanRow["worker"]>) {
  if (w.node) openNode(w.node);
  else store.openAgent(host, w.id);
}

/**
 * The card. pr: its rows; lines: the chat's ask lines; line: how the chat
 * draws an ask's card (SessionTile's, with its outcome and its act). An
 * ask on a node is drawn under it here, and the chat leaves it out
 * (SessionTile). onAsk: the asks drawn here, for the chat to leave out.
 */
export function PlanCard({ skey, pr, lines, line }: { skey: string; pr: PlanRows; lines: ChatAskLine[]; line: (l: ChatAskLine) => ReactNode }) {
  const [shown, setShown] = useState(false);
  const [closedShown, setClosedShown] = useState(false);
  const host = skey.slice(0, skey.indexOf("/"));
  const head = planHead(pr.rows);
  const open = pr.rows.filter((r) => !isClosed(r));
  const closed = pr.rows.filter(isClosed);
  const asksOf = (r: PlanRow) => lines.filter((l) => lineOnRow(l, r, pr));
  // Condensed: the nodes that wait on the person, so their asks stay in the chat; expanded: every open node.
  const rows = shown ? open : open.filter((r) => r.state === "you" || asksOf(r).some((l) => !l.outcome));
  const row = (r: PlanRow) => (
    <li key={r.key} className={"planNode " + r.state}>
      <div className="planNodeHead">
        <span className="planNodeTitle" title={r.title}>
          {r.title}
        </span>
        <span className="planNodeWord">{r.word}</span>
      </div>
      {r.worker && (
        <div className="planWorker">
          {"worked by " + r.worker.name + " · "}
          <button type="button" className="linkish" onClick={() => openWorker(host, r.worker!)} aria-label={`Open the work of ${r.worker.name} on ${r.title}`}>
            show work
          </button>
        </div>
      )}
      {asksOf(r).map((l) => line(l))}
    </li>
  );
  return (
    <div className="msg planCard" data-plan={skey}>
      <div className="planHead">
        <span className="askLineText">
          <button type="button" className="askLineGo" onClick={() => setShown((v) => !v)}>
            {head.count}
          </button>
          {head.open && <span className="planSum">{" · " + head.open}</span>}
        </span>
        <button type="button" className="askLineAct planToggle" aria-expanded={shown} onClick={() => setShown((v) => !v)}>
          {shown ? "Collapse" : "Expand"}
        </button>
      </div>
      {(rows.length > 0 || (shown && closed.length > 0)) && (
        <ol className="planNodes">
          {rows.map(row)}
          {shown && closed.length > 0 && (
            <li className="planClosed">
              <button type="button" className="linkish planClosedGo" aria-expanded={closedShown} onClick={() => setClosedShown((v) => !v)}>
                {head.closed}
              </button>
              {closedShown && <ol className="planNodes">{closed.map(row)}</ol>}
            </li>
          )}
        </ol>
      )}
    </div>
  );
}

/**
 * The composer's plan button's jump (docs/asks.md "The plan is one card in
 * the chat"): scrolls chat skey's log to its plan card, marks it and
 * expands it. False when the log draws no plan card.
 */
export function toPlan(skey: string): boolean {
  const log = [...document.querySelectorAll<HTMLElement>(".log[data-chat]")].find((el) => el.dataset.chat === skey);
  const card = log?.querySelector<HTMLElement>(".planCard");
  if (!log || !card) return false;
  for (const c of log.querySelectorAll(".askLineMark")) c.classList.remove("askLineMark");
  card.classList.add("askLineMark");
  const t = card.querySelector<HTMLButtonElement>(".planToggle");
  if (t?.getAttribute("aria-expanded") === "false") t.click();
  card.scrollIntoView?.({ block: "start", behavior: "smooth" });
  return true;
}
