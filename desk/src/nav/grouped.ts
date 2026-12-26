// The side bar grouped by what was asked (docs/product.md principle 12,
// "Grouping labels, it does not move" and "Nothing disappears";
// docs/notes/desk-asks.md phase b), with the setting on (grouping.ts):
// Needs you, Pinned, a group per folder, Earlier. Pure, from the side
// bar's own model (model.ts navModel), so it is tested. What needs the
// person beyond a session waiting on it is the ask layer's, given here as
// keys (askrows.ts, computed through askSafe): with the layer absent or
// throwing every session is still a row in its folder.
//
// A row's place holds: in its folder it keeps the place it was first given
// (newest first then, HeldOrder), whatever its state does after; it moves
// only by the person's act (pin, remove) or by age (to Earlier). A row that
// needs the person is in Needs you and in its folder.

import { folderName } from "../hosts";
import { EARLIER_MAX, isToday, todayStart, type NavModel, type NavSession } from "./model";

/** A folder's group's fold id (fold.ts): its host and its path. */
export const folderId = (host: string, cwd: string) => `folder:${host}\n${cwd}` as const;

/** The pins' section a pinned folder is kept in (pinned.ts, on the gateway), its key host, a new line, the path. */
export const FOLDER_PINS = "nav-folders";
export const folderPinKey = (host: string, cwd: string) => host + "\n" + cwd;

export interface FolderGroup {
  id: ReturnType<typeof folderId>;
  host: string;
  cwd: string;
  /** Its header: the folder's name, its host after it where two hosts have a folder of that name. */
  label: string;
  pinned: boolean;
  rows: NavSession[];
}

export interface Grouped {
  needs: NavSession[]; // each session that needs the person, also in its folder (or Pinned, or Earlier)
  pinned: NavSession[]; // the person's favorites, in their order, whatever their state
  folders: FolderGroup[]; // today's rows by folder: pinned folders first, in their pin order, then by name, then host
  earlier: NavSession[]; // the rest, newest first, EARLIER_MAX at most
  earlierCount: number;
}

const newest = (a: NavSession, b: NavSession) => (b.at ?? Infinity) - (a.at ?? Infinity);

/**
 * Where each row sits, held: a row seen for the first time takes the top
 * (a batch seen together, newest first), and keeps its rank after, so a
 * state change or a turn's activity never moves it.
 */
export class HeldOrder {
  private rank = new Map<string, number>();
  private top = 0;
  order(ns: NavSession[]): NavSession[] {
    const fresh = ns.filter((n) => !this.rank.has(n.key)).sort(newest);
    fresh.forEach((n, i) => this.rank.set(n.key, this.top - fresh.length + i));
    this.top -= fresh.length;
    const r = (n: NavSession) => this.rank.get(n.key) ?? 0;
    return [...ns].sort((a, b) => r(a) - r(b));
  }
}

/** The side bar's held order, for the page's life (a reload starts it newest first again). */
export const heldOrder = new HeldOrder();

/**
 * m grouped: needs are the keys of the rows the ask layer says need the
 * person (a session waiting on the person needs it whatever the layer
 * says); pinnedFolders the pinned folders' keys (folderPinKey), in their
 * pin order.
 */
export function groupedNav(m: NavModel, needs: ReadonlySet<string>, pinnedFolders: string[], now: number, held: HeldOrder = heldOrder): Grouped {
  const start = todayStart(now);
  const seen = new Set<string>();
  const every = m.every.filter((n) => !seen.has(n.key) && !!seen.add(n.key));
  const subs = new Set(Object.values(m.subsOf).flat().map((n) => n.key));
  const listed = new Set([...m.waiting, ...m.pinned, ...m.today].map((n) => n.key));
  const earlierAll = every.filter((n) => !listed.has(n.key) && !subs.has(n.key));
  // A session waiting on the person stays a row in its place too (today's bar lists it only in Waiting on you).
  const waitingRows = m.waiting.filter((n) => !n.fav);
  const today = held.order([...m.today, ...waitingRows.filter((n) => isToday(n, start))]);
  const earlier = [...earlierAll, ...waitingRows.filter((n) => !isToday(n, start))].sort(newest);

  const groups = new Map<string, FolderGroup>();
  const group = (host: string, cwd: string, pinned: boolean) => {
    const k = folderPinKey(host, cwd);
    let g = groups.get(k);
    if (!g) groups.set(k, (g = { id: folderId(host, cwd), host, cwd, label: folderName(cwd) || cwd, pinned, rows: [] }));
    return g;
  };
  for (const k of pinnedFolders) {
    const i = k.indexOf("\n");
    if (i > 0) group(k.slice(0, i), k.slice(i + 1), true);
  }
  for (const n of today) group(n.s.host, n.s.cwd, false).rows.push(n);
  const pinnedOrder = new Map(pinnedFolders.map((k, i) => [k, i]));
  const folders = [...groups.values()].sort((a, b) => {
    const pa = pinnedOrder.get(folderPinKey(a.host, a.cwd));
    const pb = pinnedOrder.get(folderPinKey(b.host, b.cwd));
    if (pa !== undefined || pb !== undefined) return (pa ?? Infinity) - (pb ?? Infinity);
    return a.label.localeCompare(b.label) || a.host.localeCompare(b.host) || a.cwd.localeCompare(b.cwd);
  });
  const hostsOf = new Map<string, Set<string>>();
  for (const g of folders) (hostsOf.get(g.label) ?? hostsOf.set(g.label, new Set()).get(g.label)!).add(g.host);
  for (const g of folders) if (hostsOf.get(g.label)!.size > 1) g.label += " · " + g.host;

  return {
    needs: held.order(every.filter((n) => n.activity === "waiting" || needs.has(n.key))),
    pinned: m.favorites,
    folders,
    earlier: earlier.slice(0, EARLIER_MAX),
    earlierCount: earlier.length,
  };
}
