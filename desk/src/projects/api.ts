// The hosts' projects (internal/acpgw/projects.go, docs/dun-acp.md
// "Projects (as built)"): GET /h/<host>/projects and its actions, kept for
// the page per host. Works the same direct and through the relay: every
// call is a host-scoped route through gwFetch.

import { useEffect, useSyncExternalStore } from "react";
import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import { gql, orOld, routeShape } from "../gql/client";
import { MarkProjectDocument, NewSubprojectDocument, SetProjectStatusDocument, UnmarkProjectDocument } from "../gql/graphql";
import { onModelChange } from "../model/store";
import { staleReads } from "../stale";

export type ProjectStatus = "active" | "finishing" | "done";

export interface NodeSession {
  agent: string;
  sessionId: string;
  /** As the gateway holds it: working, asking, idle, asleep, gone. */
  state: string;
}

export interface Teardown {
  session: string; // "agent:sessionId"
  started: string;
  from: string;
  stalled?: boolean;
}

export interface Outcome {
  status: "done" | "open" | "blocked";
  reason?: string;
  at: string;
  by?: string;
}

export interface ProjectNode {
  path: string;
  name: string;
  rel?: string;
  title: string;
  root?: boolean;
  status: ProjectStatus;
  created: string;
  done?: string;
  agent?: string;
  prompt?: string;
  branch?: string;
  sessions?: NodeSession[];
  teardown?: Teardown;
  outcome?: Outcome;
  git?: { top: string; branch?: string; worktree?: boolean };
  startupFrom?: string;
  teardownFrom?: string;
  missing?: boolean;
  children?: ProjectNode[];
}

export interface HostProjects {
  host: string;
  home: string;
  projects: ProjectNode[];
  stored: boolean;
  error?: string;
}

export interface SlugCheck {
  slug: string;
  valid: boolean;
  free: boolean;
  reason?: string;
  git: boolean;
  startup?: string;
  startupFrom?: string;
}

export interface SubprojectReq {
  parent: string;
  prompt: string;
  slug?: string;
  agent?: string;
  worktree?: boolean;
  start?: boolean;
}

export interface SubprojectRes {
  path: string;
  slug: string;
  title: string;
  branch?: string;
  agent?: string;
  sessionId?: string;
  session?: string;
  startupFrom?: string;
  warning?: string;
}

let byHost: Record<string, HostProjects | undefined> = {};
let fetched: Record<string, number> = {};
const asked: Record<string, number> = {}; // by host: the reads asked, so only the latest one lands
const subs = new Set<() => void>();
const FRESH_MS = 4_000;

function emit() {
  for (const f of subs) f();
}

async function call(host: string, route: string, body?: unknown): Promise<any> {
  const r = await gwFetch(hostPath(host, route), {
    credentials: "same-origin",
    ...(body === undefined ? {} : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  // An older dun-acp answers a route it lacks with the desk's page (200,
  // HTML), not a 404.
  if (!/json/i.test(r.headers.get("Content-Type") ?? "")) throw new Error(OLD);
  return r.json();
}

const OLD = "this host's dun-acp predates projects: update it to see them";

function took(host: string, j: any, act = true) {
  if (act) asked[host] = (asked[host] ?? 0) + 1; // an act's answer: a read asked before it lands no more
  byHost = { ...byHost, [host]: { host, home: j.home ?? "", projects: j.projects ?? [], stored: !!j.stored } };
  fetched = { ...fetched, [host]: Date.now() };
  emit();
}

/** Asks host for its projects (again, once they are a few seconds old). */
export async function refreshProjects(host: string, force = false): Promise<void> {
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return;
  fetched = { ...fetched, [host]: Date.now() };
  const n = (asked[host] = (asked[host] ?? 0) + 1);
  try {
    const j = await call(host, "projects");
    if (asked[host] === n) took(host, j, false); // a later read (or an act's answer) since: that, not this older one
  } catch (e) {
    if (asked[host] !== n) return;
    const msg = (e as Error).message;
    // An older gateway has no /projects: say so once, quietly.
    byHost = { ...byHost, [host]: { host, home: "", projects: [], stored: false, error: /404|not found/i.test(msg) ? OLD : msg } };
    emit();
  }
}

// A host whose projects were read reads them again when its model changes
// (an ask started in a folder, a session made) and when the page shows
// again: events, nothing on a clock. A project marked elsewhere with
// nothing asked in it yet shows at the next of those (the projects are
// not records of the model yet).
// A busy model pushes many times a second: one read per gap (stale.ts).
const staleRead: Record<string, Promise<void> | undefined> = {};
const stale = staleReads({
  started: (h) => fetched[h] ?? 0,
  busy: (h) => staleRead[h],
  read: (h) => {
    const p = refreshProjects(h, true);
    staleRead[h] = p;
    void p.finally(() => staleRead[h] === p && delete staleRead[h]);
  },
});
onModelChange((h) => void (fetched[h] && stale.mark(h)));

/** The projects of the reachable hosts, fetched as needed, again when a host's model changes, and when the page shows again. */
export function useProjects(hosts: string[]): Record<string, HostProjects | undefined> {
  const v = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => byHost,
  );
  const key = hosts.join("\n");
  useEffect(() => {
    const all = (force: boolean) => {
      for (const h of key.split("\n")) if (h) void refreshProjects(h, force);
    };
    all(true);
    const shown = () => document.visibilityState === "visible" && all(false);
    document.addEventListener("visibilitychange", shown);
    return () => document.removeEventListener("visibilitychange", shown);
  }, [key]);
  return v;
}

export function projectsOf(host: string): HostProjects | undefined {
  return byHost[host];
}

/** POST /projects/<act>: the mutation where the path serves /api/, else the route. Both answer GET /projects' answer. */
function projectWrite(host: string, act: "mark" | "unmark" | "status", body: { path: string; action?: string }): Promise<any> {
  const typed = async () => {
    const v = { body };
    const d =
      act === "mark"
        ? (await gql(host, MarkProjectDocument, v)).dun.v1.markProject
        : act === "unmark"
          ? (await gql(host, UnmarkProjectDocument, v)).dun.v1.unmarkProject
          : (await gql(host, SetProjectStatusDocument, v)).dun.v1.setProjectStatus;
    return routeShape<any>(d, []);
  };
  return orOld(host, typed, () => call(host, "projects/" + act, body));
}

/** Marks path a project. It is listed at once (docs/product.md tenet 9
 *  "Instant": adding a context shows it), as the host will list it, until
 *  the host answers with its own list; a refusal takes it out again, and
 *  throws. */
export async function markProject(host: string, path: string): Promise<void> {
  const have = byHost[host];
  const listed = !!have?.projects.some((n) => n.path === path);
  if (have && !listed) {
    const name = path.replace(/\/+$/, "").slice(path.replace(/\/+$/, "").lastIndexOf("/") + 1) || path;
    byHost = { ...byHost, [host]: { ...have, projects: [...have.projects, { path, name, title: name, status: "active", created: new Date().toISOString() }] } };
    emit();
  }
  try {
    took(host, await projectWrite(host, "mark", { path }));
  } catch (e) {
    const now = byHost[host];
    if (now && !listed) {
      byHost = { ...byHost, [host]: { ...now, projects: now.projects.filter((n) => n.path !== path) } };
      emit();
    }
    throw e;
  }
}

export async function unmarkProject(host: string, path: string): Promise<void> {
  took(host, await projectWrite(host, "unmark", { path }));
}

/** Done (runs the teardown), retry, force-done, reopen. */
export async function projectAction(host: string, path: string, action: "done" | "retry" | "force-done" | "reopen"): Promise<void> {
  took(host, await projectWrite(host, "status", { path, action }));
}

export function checkSlug(host: string, parent: string, prompt: string, slug: string): Promise<SlugCheck> {
  const q = new URLSearchParams({ parent, prompt: prompt.slice(0, 400), slug });
  return call(host, "projects/slug?" + q.toString());
}

export async function newSubproject(host: string, req: SubprojectReq): Promise<SubprojectRes> {
  const res: SubprojectRes = await orOld(
    host,
    () => gql(host, NewSubprojectDocument, { body: req }).then((d) => routeShape<SubprojectRes>(d.dun.v1.newSubproject, [])),
    () => call(host, "projects/new", req),
  );
  void refreshProjects(host, true);
  return res;
}
