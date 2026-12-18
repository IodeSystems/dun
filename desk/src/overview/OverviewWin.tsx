// The Overview window (overview/OverviewWin.tsx; docs/dun-acp.md "Plans and
// asks in the desk"): the responsibility-first view — what the person owns,
// across every plan and host. The first list is the owned items (asks and
// outbox items), oldest first, each one line naming its step and its task.
// Nothing expands until opened.

import * as store from "../store";
import { usePlans } from "../plans/plans";
import { ownedItems, type OwnedItem } from "./overview";
import { openAsker } from "../plans/AskCard";
import "../plans/plans.css";
import "./overview.css";

/** Opens the item: a live ask opens its session, a kept ask goes full screen. */
function openItem(it: OwnedItem) {
  if (it.ask.live) {
    openAsker(it.host, it.ask, "tab");
  } else {
    store.openAskFull(it.host, it.id);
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

/** The Overview window: the owned items, oldest first. */
export function OverviewWin() {
  const st = store.useStore((s) => s);
  const { asks } = usePlans(st);
  const items = ownedItems(asks);
  const key = (it: OwnedItem) => it.host + "\n" + it.id;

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
    </div>
  );
}