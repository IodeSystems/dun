---
question: How should a tile's tabs be organized when there are many?
source: Carl 2026-12-12 ("we need to look into tab organization"; "When there are lots of tabs, we need to handle it gracefully")
---
## 2026-12-12: what is built, and four open questions

Built (docs/dun-acp.md "The tab strip"): a tab is the session's name and
one dot, amber while waiting; only the active tab adds the identicon and
the left-clipped folder. Tabs keep a readable width and the strip
scrolls, keeping the active tab in view. "+N" at the end lists every tab,
the waiting ones first, with a filter past eight, and carries an amber
dot when a hidden tab waits. The tile's buttons show on hover or focus.
On the phone nothing changes: there is no strip, and the overview's
cards and the swipe already show every window.

Open, for Carl to decide (not built):

1. **Group or order the tabs?** (waiting first, by folder or project.)
   Recommendation: no reordering of the strip itself. Tabs that move by
   themselves break the place memory that tabs give, and a waiting tab
   would jump under the pointer. The "+N" list already puts the waiting
   first, and the side bar is the place for grouping by project. A
   drag reorders the strip by hand, as today.
2. **Open a session's own windows (its terminal, browser, editor) as
   tabs beside it?** Recommendation: yes, as the next tab in the
   session's own tile, not a new column. They belong to that session,
   and a new column for each would push the person's other sessions
   into tabs. The session tile button (Terminal) used to split down;
   it now places as any new window does until this is decided.
3. **When the columns are full, should the leftmost tile collect new
   windows (as built) or should the least recently used column fold?**
   Recommendation: keep the leftmost tile collecting. Folding by recency
   moves windows the person did not touch, and the result depends on
   history they cannot see. If the leftmost tile grows too long, the
   overflow list handles it.
4. **A cap on tabs per tile?** Recommendation: no cap. A cap has to do
   something at the limit (refuse, close the oldest, or spill to
   another tile), and each surprises more than a long strip does. With
   scrolling, "+N" and its filter, twenty or more tabs stay usable
   (screenshot: panes-manytabs.png, 21 tabs).
