// A session's tracked work in the side bar (tree.ts): the quiet count on
// its row that opens and shuts the tree, and the tree's rows under it,
// each indented by its depth. Every tree starts shut and nothing opens one
// by itself (docs/decisions.md "The side bar shows only signals"). A click
// on an item opens the chat of whoever works it (store.openAgent), or, a
// step nobody works, its place in its plan.

import { useSyncExternalStore } from "react";
import * as store from "../store";
import { StatusIcon } from "./SessRows";
import { moveWord, stepActivity, treeCount, treeOpens, type TreeItem } from "./tree";

// The trees open now, by key (a session row's, or a nested item's): none at first, none kept across a reload.
let opened = new Set<string>();
const subs = new Set<() => void>();

export function toggleTree(key: string) {
  opened = new Set(opened);
  if (!opened.delete(key)) opened.add(key);
  for (const f of subs) f();
}

export function resetTreesForTest() {
  opened = new Set();
  for (const f of subs) f();
}

export function useTreeOpen(key: string): boolean {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => opened.has(key),
    () => false,
  );
}

/** Opens a tree item: the chat of whoever works it, else its step's place in its plan. */
export function openItem(it: TreeItem, how: "new" | "tab" | "right" | "down" = "new") {
  const go = treeOpens(it);
  if (!go) return;
  if ("agent" in go) store.openAgent(it.host, go.agent);
  else store.openPlans({ host: it.host, session: go.plan, step: go.step }, how);
}

/** The count on a row with tracked work: what is inside, a button that opens and shuts its tree. */
export function TreeToggle({ tkey, items, name }: { tkey: string; items: TreeItem[]; name: string }) {
  const open = useTreeOpen(tkey);
  const n = treeCount(items);
  if (!n) return null;
  return (
    <button
      className={"navTreeBtn" + (open ? " open" : "")}
      aria-expanded={open}
      aria-label={`${open ? "Hide" : "Show"} ${name}'s tracked work: ${n} item${n === 1 ? "" : "s"}`}
      title={`${n} tracked: steps and sub-agents`}
      onClick={() => toggleTree(tkey)}
    >
      {n}
      <svg className="navChev" width={9} height={9} viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M6 4l4 4-4 4" />
      </svg>
    </button>
  );
}

/** A session row's tree, as the list item after the row's, when it is open. */
export function SessTree({ tkey, items, onOpen }: { tkey: string; items: TreeItem[]; onOpen: (it: TreeItem) => void }) {
  const open = useTreeOpen(tkey);
  if (!open || !items.length) return null;
  return (
    <li className="navTreeWrap">
      <TreeList tkey={tkey} items={items} onOpen={onOpen} />
    </li>
  );
}

/** A tree's rows, when its key's tree is open. */
export function TreeList({ tkey, items, depth = 1, onOpen }: { tkey: string; items: TreeItem[]; depth?: number; onOpen: (it: TreeItem) => void }) {
  const open = useTreeOpen(tkey);
  if (!open || !items.length) return null;
  return (
    <ul className="navList navTree" role="group">
      {items.map((it) => (
        <TreeRow key={it.key} it={it} depth={depth} onOpen={onOpen} />
      ))}
    </ul>
  );
}

const moveTips: Record<string, string> = { you: "waiting on you", someone: "waiting on someone", checking: "a check watches it", scheduled: "scheduled" };

function TreeRow({ it, depth, onOpen }: { it: TreeItem; depth: number; onOpen: (it: TreeItem) => void }) {
  const word = moveWord(it);
  const go = treeOpens(it);
  const tkey = "item:" + it.host + "\n" + it.key;
  const whose = !go ? "" : "agent" in go ? (it.kind === "agent" ? "opens its chat" : "opens the chat of whoever works it") : "opens its place in the plan";
  const tip = [it.full, it.was && "was " + it.was, it.kind === "agent" ? "sub-agent" : it.status, word && moveTips[word], it.retargeted && "retargeted from " + it.retargeted, whose].filter(Boolean).join(" · ");
  return (
    <li className="navTreeItem" style={{ ["--depth" as string]: depth }}>
      <div className="navTreeLine">
        <button className={"navB navTreeRow" + (it.status === "done" || it.status === "dropped" ? " quiet" : "")} onClick={() => onOpen(it)} title={tip} aria-label={tip} disabled={!go}>
          <StatusIcon activity={stepActivity(it)} />
          <span className="navT">{it.title}</span>
          {word && <span className={"navM" + (it.move === "you" ? " navAsks" : "")}>{word}</span>}
        </button>
        {it.retargeted && <div className="navTreeNote">retargeted from {it.retargeted}</div>}
        <TreeToggle tkey={tkey} items={it.children} name={it.title} />
      </div>
      <TreeList tkey={tkey} items={it.children} depth={depth + 1} onOpen={onOpen} />
    </li>
  );
}
