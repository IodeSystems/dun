// A new desk: the gateway serves the desk's index.html uncached and its
// assets under hashed names, so a new build is a new entry script name. An
// open tab keeps running the build it loaded; this notices a newer one (on
// return to the tab, on reconnect, and every few minutes) and offers a
// reload in a bar at the top. It never reloads by itself: a half-typed
// message would be lost.

/**
 * An unstable build's version (CI's unsigned build of dev, docs/relay.md
 * "Channels"): the newest tag plus a dev suffix, vX.Y.Z-rc.N.dev.M.g<sha>
 * after an rc and vX.Y.Z-dev.M.g<sha> after a final (vX.Y.Z-beta.N.g<sha>
 * before three channels), read as the version and the short sha; null for
 * anything else.
 */
export function unstableOf(version: string | undefined): { version: string; sha: string } | null {
  const m = /^(v\d+\.\d+\.\d+-(?:(?:rc\.\d+\.)?dev|beta)\.\d+)(?:\.g([0-9a-f]{4,40}))?$/.exec(version ?? "");
  return m ? { version: m[1], sha: m[2] ?? "" } : null;
}

/**
 * What a dun-acp says it is, for the hosts window and the System dialog:
 * "dun-acp v0.20.0" for a signed release's build, "dun-acp unstable
 * v0.20.4-dev.12 · 1a2b3c4" for an unstable build, else the version with
 * "development build" (docs/relay.md "Updating"). An older gateway reports
 * no version: "".
 */
export function releaseLabel(version: string | undefined, release: boolean | undefined): string {
  if (release && version) return `dun-acp ${version}`;
  if (!version) return "";
  const b = unstableOf(version);
  if (b) return `dun-acp unstable ${b.version}${b.sha ? ` · ${b.sha}` : ""}`;
  return `dun-acp ${version} · development build`;
}

/** The hover text of a build's label. */
export function releaseTitle(version: string | undefined, release: boolean | undefined): string {
  if (release) return "A signed dun release";
  if (unstableOf(version)) return "Unstable: CI's build of dev, unsigned (the unstable channel)";
  return "Not a signed release: built from source";
}

const ENTRY = /\/assets\/index-[\w-]+\.js/;
const EVERY_MS = 3 * 60_000;

/** The entry script a page of index.html names, or "" (exported for tests). */
export function entryOf(html: string): string {
  return ENTRY.exec(html)?.[0] ?? "";
}

function mine(): string {
  for (const s of Array.from(document.querySelectorAll<HTMLScriptElement>("script[type=module][src]"))) {
    const e = entryOf(new URL(s.src, location.href).pathname);
    if (e) return e;
  }
  return ""; // the dev server: no hashed entry, nothing to compare
}

/** This page's desk build: its entry script's hashed name ("index-AbC123"), "dev" on the dev server. */
export function deskBuild(): string {
  try {
    return mine().replace(/^.*\/assets\/|\.js$/g, "") || "dev";
  } catch {
    return "";
  }
}

let shown = false;
let last = 0;
// The serving dun-acp's version, asked when its desk changed: "dun-acp
// updated to v0.21.0" (main.tsx gives it; none: the plain words).
let versionOf: (() => Promise<string>) | undefined;

/** What the reload bar says: the dun-acp the new desk came with, when known (exported for tests). */
export function newDeskWords(version: string): string {
  return version ? `dun-acp updated to ${version} — reload to get the new desk.` : "A new version of the desk is ready.";
}

/**
 * The gateway may have restarted on a new build (its version changed in
 * /hosts): look for a new desk now rather than at the next interval.
 */
export function checkDeskSoon() {
  last = 0;
  void check();
}

async function check() {
  const have = mine();
  if (!have || shown || Date.now() - last < 15_000) return;
  last = Date.now();
  try {
    const r = await fetch("/", { cache: "no-store", credentials: "same-origin" });
    if (!r.ok) return;
    const now = entryOf(await r.text());
    if (now && now !== have) show(await (versionOf?.() ?? Promise.resolve("")).catch(() => ""));
  } catch {
    /* offline: try again later */
  }
}

function show(version: string) {
  shown = true;
  const bar = document.createElement("div");
  bar.className = "newDesk";
  bar.setAttribute("role", "status");
  const text = document.createElement("span");
  text.textContent = newDeskWords(version);
  const later = document.createElement("button");
  later.type = "button";
  later.textContent = "Later";
  later.onclick = () => bar.remove();
  const go = document.createElement("button");
  go.type = "button";
  go.className = "primary";
  go.textContent = "Reload";
  go.onclick = () => location.reload();
  bar.append(text, later, go); // the primary action on the right
  document.body.append(bar);
}

export function startVersionCheck(version?: () => Promise<string>) {
  versionOf = version;
  if (!mine()) return;
  addEventListener("visibilitychange", () => document.visibilityState === "visible" && void check());
  addEventListener("online", () => void check());
  addEventListener("focus", () => void check());
  setInterval(() => void check(), EVERY_MS);
}
