// The switch between the Asks view's two data paths (docs/model.md "The
// desk's store"; new beside old): on, the view reads its asks from the
// hosts' models (store.ts, asks.ts) and polls nothing; off (the default
// until the core flows' trials pass on it), from the five lists as before
// (data.ts useAsks, model.ts asksOf). `?asks=model` in the URL, or
// localStorage "dun-acp.asksModel" = "1", turns it on; "0" or `?asks=lists`
// off.

const KEY = "dun-acp.asksModel";

/** Whether the Asks view reads the hosts' models. */
export function asksOnModel(): boolean {
  try {
    const q = new URLSearchParams(globalThis.location?.search ?? "").get("asks");
    if (q === "model" || q === "lists") localStorage.setItem(KEY, q === "model" ? "1" : "0");
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}
