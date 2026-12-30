// The Overview window (overview/OverviewWin.tsx; docs/dun-acp.md "Plans and
// asks in the desk"): the responsibility-first view — what the person owns,
// across every plan and host. The first list is the owned items (asks and
// outbox items), oldest first, each one line naming its step and its task.
// Then what is being checked on their behalf: each plan's watches and each
// not-met need on another plan's step, one line each naming that step and
// its state. Nothing expands until opened.

import { useEffect, useState } from "react";
import * as store from "../store";
import { openAsk } from "../plans/ChatAsks";
import { listLiving, POLL_MS, type LiveItem } from "../plans/living";
import { usePlans, type Plan } from "../plans/plans";
import { checkingItems, livingKey, ownedItems, type CheckingItem, type OwnedItem } from "./overview";
import { openAsker } from "../plans/AskCard";
import "../plans/plans.css";
import "./overview.css";

/** Opens the item: a live ask opens its session, a kept ask goes full screen. */
function openItem(it: OwnedItem) {
  if (it.ask.live) {
    openAsker(it.host, it.ask, "tab");
  } else {
    openAsk(it.host, it.id, "new", it.ask);
  }
}

/** One owned item as a single line: its step and its task, nothing expanded. */
function OwnedRow({ it, onOpen }: { it: OwnedItem; onOpen: () => void }) {
  const step = it.step || it.ask.question;
  const task = it.task;
  return (
    <li className="ovItem">
      <button className="ovRow" onClick={onOpen} title={[step, task].filter(Boolean).join(" — ")}>
        <span className="ovStep">{step}</span>
        {task && <span className="ovTask">{task}</span>}
        {it.outbox && <span className="ovOutbox" title="outbox item">↗</span>}
      </button>
    </li>
  );
}

/**
 * What is being checked, read alongside the plans: one /plans/living read
 * per open plan (a host that has none answers 404, which leaves the list
 * empty rather than failing), then again every POLL_MS while the page
 * shows — the cadence the plan view reads them at.
 */
function useChecking(plans: Plan[]): CheckingItem[] {
  const [living, setLiving] = useState<Record<string, LiveItem[]>>({});
  const keys = plans.map((p) => livingKey(p.host, p.session)).join("\n");
  useEffect(() => {
    let live = true;
    const read = () =>
      void Promise.all(
        plans.map((p) =>
          listLiving(p.host, p.session).then(
            (items) => [livingKey(p.host, p.session), items ?? []] as const,
            () => [livingKey(p.host, p.session), [] as LiveItem[]] as const,
          ),
        ),
      ).then((rs) => {
        if (!live) return;
        const m: Record<string, LiveItem[]> = {};
        for (const [k, v] of rs) m[k] = v;
        setLiving(m);
      });
    read();
    const t = setInterval(() => document.visibilityState === "visible" && read(), POLL_MS);
    return () => {
      live = false;
      clearInterval(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [keys]);
  return checkingItems(plans, living);
}

/** One thing being checked as a single line: the step it checks and that step's state, nothing expanded. */
function CheckingRow({ it, onOpen }: { it: CheckingItem; onOpen: () => void }) {
  return (
    <li className="ovItem">
      <button className="ovRow ovCheck" onClick={onOpen} title={[it.command, it.task].filter(Boolean).join(" — ") || undefined}>
        <span className="ovStep">{it.step}</span>
        <span className="ovCheckState">{it.state}</span>
        {it.task && <span className="ovTask">{it.task}</span>}
      </button>
    </li>
  );
}

/** The Overview window: the owned items, oldest first, then what is being checked. */
export function OverviewWin() {
  const st = store.useStore((s) => s);
  const { plans, asks } = usePlans(st);
  const items = ownedItems(asks);
  const checking = useChecking(plans);
  const key = (it: OwnedItem) => it.host + "\n" + it.id;
  const ckey = (it: CheckingItem) => (it.watch ? "w" : "x") + "\n" + it.host + "\n" + it.session + "\n" + (it.watch ? it.key : it.step);

  return (
    <div className="pane overviewWin">
      {items.length === 0 ? (
        <p className="muted">Nothing you own right now.</p>
      ) : (
        <ul className="ovList">
          {items.map((it) => (
            <OwnedRow key={key(it)} it={it} onOpen={() => openItem(it)} />
          ))}
        </ul>
      )}
      {checking.length > 0 && (
        <>
          <h3 className="plSub plSubQuiet">Being checked</h3>
          <ul className="ovList ovChecking" aria-label="Being checked">
            {checking.map((it) => (
              <CheckingRow key={ckey(it)} it={it} onOpen={() => store.openPlans({ host: it.host, session: it.session })} />
            ))}
          </ul>
        </>
      )}
    </div>
  );
}