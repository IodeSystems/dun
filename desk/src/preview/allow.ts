// Which loopback ports the person let the desk show (docs/dun-acp.md
// "Links resolve to previews"): a port is a service on the session's host,
// so the first preview of one asks ("Show localhost:5173 from box?"), and
// the answer is kept per host and port in this browser (localStorage).

const KEY = "dun-acp.previews.ports";
const MAX = 500;

function storage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

function read(): string[] {
  try {
    const v = JSON.parse(storage()?.getItem(KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
  } catch {
    return [];
  }
}

const key = (host: string, port: number) => `${host}:${port}`;

export function portAllowed(host: string, port: number): boolean {
  return read().includes(key(host, port));
}

export function allowPort(host: string, port: number) {
  const all = read().filter((k) => k !== key(host, port));
  all.push(key(host, port));
  try {
    storage()?.setItem(KEY, JSON.stringify(all.slice(-MAX)));
  } catch {
    /* kept for this page only: it asks again next time */
  }
}

/** Forgets every port (tests). */
export function resetPorts() {
  try {
    storage()?.removeItem(KEY);
  } catch {
    /* nothing kept */
  }
}
