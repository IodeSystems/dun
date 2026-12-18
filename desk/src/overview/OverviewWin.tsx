// The Overview window (overview/OverviewWin.tsx; docs/dun-acp.md "Plans and
// asks in the desk"): the responsibility-first view — what the person owns,
// across every plan and host. The first list is the owned items (asks and
// outbox items), oldest first, each one line naming its step and its task.
// Nothing expands until opened.

import * as store from "../store";
import { usePlans } from "../plans/plans";
import { ownedItems, type OwnedItem } from "./overview";
import "../plans/plans.css";

/** Opens the item: its ask full screen (the Plans window's ask view). */
function openItem(it: OwnedItem) {
  store.openAskFull(it.host, it.id);
}

/** One owned item as a single line: its step and its task, nothing expanded. */
function OwnedRow({ it, onOpen }: { it: OwnedItem; onOpen: () => void }) {
  const label = [it.step, it.task].filter(Boolean).join(" — ") || it.ask.question;
  return (
    <li className="ovItem">
      <button className="ovRow" onClick={onOpen} title={label}>
        <span className="ovStep">{it.step}</span>
        <span className="ovTask">{it.task}</span>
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