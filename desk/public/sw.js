// dun's service worker: Web Push and notification clicks, nothing else
// (docs/dun-acp.md "Notifications"; docs/decisions.md "Desk notifications").
// No fetch handler and no cache: no request of the desk's goes through it.
// The desk (src/notify.ts) registers it once per host, at scope
// /push/<host>/, a path no page of the desk's is at, so it controls no page
// either; each registration holds that host's subscription, made with its
// gateway's VAPID key.

const NAMES = { ask: ["ask", "asks"], outbox: ["outbox item", "outbox items"], budget: ["budget pause", "budget pauses"], permission: ["permission", "permissions"] };
const KINDS = ["ask", "outbox", "budget", "permission"]; // as notify.ts KINDS

/** "2 asks, 1 budget pause". */
function summary(counts) {
  return KINDS.filter((k) => (counts?.[k] ?? 0) > 0)
    .map((k) => `${counts[k]} ${NAMES[k][counts[k] === 1 ? 0 : 1]}`)
    .join(", ");
}

/** An item's key, as notify.ts itemKey makes it: the tag, so the desk's own notification of it and this one are one. */
function itemKey(host, open) {
  if (open.startsWith("wait:")) return `wait:${host}/${open.slice(5)}`;
  const i = open.indexOf(":");
  return `${open.slice(0, i)}:${host}:${open.slice(i + 1)}`;
}

self.addEventListener("install", () => self.skipWaiting());

self.addEventListener("push", (e) => {
  let p = {};
  try {
    p = e.data ? e.data.json() : {};
  } catch {
    /* not ours: a plain notice */
  }
  const host = typeof p.host === "string" ? p.host : "";
  const open = typeof p.open === "string" ? p.open : "";
  const n = Object.values(p.counts ?? {}).reduce((a, b) => a + (Number(b) || 0), 0);
  const title = n > 1 ? `${n} things wait on you` : "Waiting on you";
  const body = Array.isArray(p.titles) && p.titles.length ? p.titles.join("\n") : [summary(p.counts) || "Something waits on you", host].filter(Boolean).join(" · ");
  const tag = n === 1 && host && open ? itemKey(host, open) : "dun-acp.waiting";
  const shown = self.registration.showNotification(title, { body, tag, icon: "/icon-192.png", data: { host, open } });
  const badge = typeof p.waiting === "number" && navigator.setAppBadge ? navigator.setAppBadge(p.waiting).catch(() => {}) : Promise.resolve();
  e.waitUntil(Promise.all([shown, badge]));
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const { host, open } = e.notification.data ?? {};
  e.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((ws) => {
      // A desk's window, not a pop-out (?win=): it opens the item and comes to the front.
      const w = ws.find((c) => !new URL(c.url).searchParams.has("win")) ?? ws[0];
      if (w) {
        if (host && open) w.postMessage({ type: "dun-open", host, open });
        return w.focus();
      }
      return self.clients.openWindow(host && open ? "/?open=" + encodeURIComponent(host + "\n" + open) : "/");
    }),
  );
});
