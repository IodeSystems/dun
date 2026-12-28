// A tab's menu (docs/dun-acp.md "A tab's menu"; Carl 2026-12-28: "Dun
// needs a context menu on the tabs -- rename, close, etc."): a right-click,
// Shift+F10 or the Menu key on a tile's tab, or a long press on touch
// (TabDrag.tsx tabPress: held and let go without a move). The desk's one
// menu (forms/Menu.tsx). Only what applies to that window is listed, in
// three groups: the window itself, where it is, closing it.

import { useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { Menu, menuOpenProps, type MenuAt, type MenuItem } from "../forms/Menu";
import { winSessionKey } from "../hosts";
import { addFavorite, isFavorite, removeFavorite, useFavorites } from "../nav/favorites";
import * as popout from "../popout";
import { renameSession } from "../recent";
import * as store from "../store";
import * as wm from "../wm";
import { dragging } from "./TabDrag";

interface TabUi {
  menu: { win: string; leaf: string; at: MenuAt } | null;
  renaming: string | null; // the window whose tab is a name field
}

let ui: TabUi = { menu: null, renaming: null };
const subs = new Set<() => void>();
export function setTabUi(p: Partial<TabUi>) {
  ui = { ...ui, ...p };
  for (const f of subs) f();
}
export function useTabUi(): TabUi {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => ui,
    () => ui,
  );
}

/** Opens window win's tab menu, a tab of tile leaf. */
export function openTabMenu(win: string, leaf: string, at: MenuAt) {
  setTabUi({ menu: { win, leaf, at } });
}

/**
 * A tab's props that open its menu: right-click, Shift+F10, the Menu key.
 * A touch browser's contextmenu during a long press is the drag's
 * (tabPress opens the menu when the finger lifts without a move).
 */
export function tabMenuProps(win: string, leaf: string) {
  const p = menuOpenProps((at) => openTabMenu(win, leaf, at));
  return {
    ...p,
    onContextMenu: (e: React.MouseEvent<HTMLElement>) => {
      if (dragging()) return e.preventDefault();
      p.onContextMenu(e);
    },
  };
}

/** What window w's Rename… saves: a chat renames its session on its host; any other window gets a label on this desk. */
export function renameWin(id: string, name: string): Promise<void> {
  const w = store.get().wins[id];
  if (w?.kind === "session") return renameSession(w.host, w.agent, w.sessionId, name);
  store.setWinLabel(id, name);
  return Promise.resolve();
}

/** The text a window's Copy item puts on the clipboard, and its words; null when it has none. */
function copyOf(w: store.Win): { label: string; text: string } | null {
  if (w.kind === "session") return { label: "Copy chat id", text: w.sessionId };
  if (w.kind === "editor" || w.kind === "files") return { label: "Copy path", text: w.path };
  if (w.kind === "preview" && w.path) return { label: "Copy path", text: w.path };
  return null;
}

/**
 * The layout after moving win's tab: to the tile beside its own (h, l),
 * or to a new column at the desk's right edge; null when that changes
 * nothing. A move arranges what is drawn (wm.commit), as a drag does.
 */
function moved(win: string, leaf: string, to: "h" | "l" | "column"): wm.Layout | null {
  const fit = store.fitNow();
  const l = wm.commit(store.get().layout, fit);
  let next: wm.Layout;
  if (to === "column") {
    const r = wm.placeTab(l, win, { kind: "edge", side: "right" }, fit);
    if (r.fell) return null; // no room: it would only land in a tile
    next = r.layout;
  } else {
    const other = wm.neighbor(l, leaf, to);
    const o = other ? wm.findLeaf(l, other) : undefined;
    if (!o) return null;
    next = wm.moveTab(l, win, { kind: "pane", pane: o.id, index: o.tabs.length });
  }
  return next === l ? null : next;
}

/** The items for window win's tab in tile leaf, in groups. */
export function tabItems(win: string, leafId: string): MenuItem[][] {
  const st = store.get();
  const w = st.wins[win];
  const leaf = wm.findLeaf(wm.commit(st.layout, store.fitNow()), leafId) ?? wm.findLeaf(st.layout, leafId);
  if (!w || !leaf) return [];
  const own: MenuItem[] = [{ label: "Rename…", run: () => setTabUi({ renaming: win }) }];
  if (w.kind === "session") {
    const key = winSessionKey(w);
    own.push(
      isFavorite(key)
        ? { label: "Unpin", run: () => void removeFavorite(key) }
        : { label: "Pin", run: () => void addFavorite({ host: w.host, agent: w.agent, sessionId: w.sessionId, cwd: w.cwd, title: st.sessions[key]?.title }) },
    );
  }
  const copy = copyOf(w);
  if (copy && navigator.clipboard)
    own.push({
      label: copy.label,
      run: () =>
        void navigator.clipboard.writeText(copy.text).then(
          () => store.toast("Copied."),
          () => store.toast("The browser did not let the desk copy it."),
        ),
    });

  const where: MenuItem[] = [];
  if (!st.popout) {
    if (st.popped[win]) where.push({ label: "Show its window", run: () => popout.showPopout(win) });
    else where.push({ label: "Pop out", run: () => popout.popOut(win) });
  }
  const zoomed = st.layout.zoom === leaf.id;
  where.push({ label: zoomed ? "Restore" : "Maximize", run: () => store.layout((l) => (zoomed ? wm.toggleZoom(l) : wm.toggleZoom(wm.focus(wm.activate(l, win), leaf.id)))) });
  for (const [to, label] of [
    ["h", "Move to the tile on the left"],
    ["l", "Move to the tile on the right"],
    ["column", "Move to a new column"],
  ] as const) {
    if (!moved(win, leaf.id, to)) continue;
    where.push({
      label,
      run: () => {
        const next = moved(win, leaf.id, to);
        if (next) store.set({ layout: next });
      },
    });
  }

  const i = leaf.tabs.indexOf(win);
  const others = leaf.tabs.filter((x) => x !== win);
  const right = i >= 0 ? leaf.tabs.slice(i + 1) : [];
  const closing: MenuItem[] = [{ label: "Close", run: () => store.closeWin(win) }];
  if (others.length) closing.push({ label: "Close other tabs", run: () => others.forEach((x) => store.closeWin(x)) });
  if (right.length) closing.push({ label: "Close tabs to the right", run: () => right.forEach((x) => store.closeWin(x)) });
  return [own, where, closing];
}

/** The open tab menu of tile leaf, if any. */
export function TabMenu({ leaf, title }: { leaf: string; title: (id: string) => string }) {
  const u = useTabUi();
  useFavorites(); // Pin follows the list
  store.useStore((s) => s.layout); // the moves follow the layout
  const m = u.menu;
  if (!m || m.leaf !== leaf) return null;
  return createPortal(<Menu at={m.at} label={`${title(m.win)}: tab`} groups={tabItems(m.win, m.leaf)} onClose={() => setTabUi({ menu: null })} />, document.body);
}
