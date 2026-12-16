// "Prove isolation", the browser's half (docs/relay.md "Isolation:
// proving nothing mixes"): this origin's own storage searched for strings
// of another system. Everything an origin keeps is read: localStorage,
// sessionStorage, every IndexedDB database and store (keys and values),
// its cookies and its Cache Storage's URLs. A needle is found as it is,
// in base64 or in hex (as internal/isolation's scan looks). The only
// place another system's address may be is the switcher's list
// (shell/systems.ts KNOWN_KEY), the person's own crossing; it is skipped
// for its addresses and searched for everything else.

import { b64, hex, utf8 } from "./bytes";

export interface Found {
  needle: string;
  where: string;
}

/** What one stored value reads as, for the search: strings, numbers, bytes (as base64 and hex too). */
function flatten(v: unknown, out: string[], depth = 0) {
  if (depth > 12 || v === null || v === undefined) return;
  if (typeof v === "string") out.push(v);
  else if (typeof v === "number" || typeof v === "boolean" || typeof v === "bigint") out.push(String(v));
  else if (v instanceof Uint8Array) out.push(b64(v), hex(v));
  else if (v instanceof ArrayBuffer) flatten(new Uint8Array(v), out, depth + 1);
  else if (ArrayBuffer.isView(v)) flatten(new Uint8Array(v.buffer, v.byteOffset, v.byteLength), out, depth + 1);
  else if (typeof CryptoKey !== "undefined" && v instanceof CryptoKey) out.push(`CryptoKey(${v.type},${(v.algorithm as { name: string }).name})`);
  else if (Array.isArray(v)) for (const x of v) flatten(x, out, depth + 1);
  else if (typeof v === "object") for (const [k, x] of Object.entries(v as object)) (out.push(k), flatten(x, out, depth + 1));
}

/** The forms a needle is searched in: itself, its UTF-8 as base64 (padded or not) and hex. */
export function forms(needle: string): string[] {
  const u = utf8(needle);
  const b = b64(u);
  const out = [needle, b.replace(/=+$/, ""), hex(u)];
  if (/^[0-9a-f]+$/.test(needle) && needle.length % 2 === 0) {
    // A hex id (a label, a mailbox) also as its bytes' base64.
    const bytes = Uint8Array.from(needle.match(/../g)!.map((x) => parseInt(x, 16)));
    out.push(b64(bytes).replace(/=+$/, ""));
  }
  return out.filter((f) => f.length >= 8);
}

/** Every place this origin keeps something: [where, its text], one per stored item. */
export async function originDump(): Promise<[string, string][]> {
  const out: [string, string][] = [];
  for (const [name, s] of [
    ["localStorage", localStorage],
    ["sessionStorage", sessionStorage],
  ] as const)
    for (let i = 0; i < s.length; i++) {
      const k = s.key(i)!;
      out.push([`${name}[${k}]`, k + "\n" + (s.getItem(k) ?? "")]);
    }
  if (typeof document !== "undefined" && document.cookie) out.push(["cookies", document.cookie]);
  if (typeof indexedDB !== "undefined" && typeof indexedDB.databases === "function") {
    for (const d of await indexedDB.databases()) {
      if (!d.name) continue;
      const db = await new Promise<IDBDatabase | null>((res) => {
        const r = indexedDB.open(d.name!);
        r.onsuccess = () => res(r.result);
        r.onerror = () => res(null);
        r.onupgradeneeded = () => r.transaction?.abort();
      });
      if (!db) continue;
      try {
        for (const store of Array.from(db.objectStoreNames)) {
          const [keys, vals] = await new Promise<[IDBValidKey[], unknown[]]>((res) => {
            const t = db.transaction(store);
            const os = t.objectStore(store);
            const k = os.getAllKeys();
            const v = os.getAll();
            t.oncomplete = () => res([k.result, v.result]);
            t.onerror = () => res([[], []]);
          });
          keys.forEach((k, i) => {
            const parts: string[] = [];
            flatten(k, parts);
            flatten(vals[i], parts);
            out.push([`indexedDB ${d.name}/${store}[${String(k)}]`, parts.join("\n")]);
          });
        }
      } finally {
        db.close();
      }
    }
  }
  if (typeof caches !== "undefined") {
    try {
      for (const name of await caches.keys()) {
        const c = await caches.open(name);
        out.push([`cache ${name}`, (await c.keys()).map((r) => r.url).join("\n")]);
      }
    } catch {
      /* none */
    }
  }
  return out;
}

/**
 * Where in this origin's storage any needle is. allowIn: a storage place
 * (as originDump names it) where these needles are the person's own and
 * not a finding (the switcher's list holds the other systems' addresses).
 */
export async function scanOrigin(needles: string[], allowIn: { where: string; needles: string[] }[] = []): Promise<Found[]> {
  const found: Found[] = [];
  const dump = await originDump();
  for (const n of needles) {
    const fs = forms(n);
    for (const [where, text] of dump) {
      if (allowIn.some((a) => a.where === where && a.needles.includes(n))) continue;
      if (fs.some((f) => text.includes(f))) found.push({ needle: n, where });
    }
  }
  return found;
}
