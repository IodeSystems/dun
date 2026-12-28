// A tool call's ACP updates as rows (ToolWin.tsx "ACP updates"; Carl
// 2026-12-28: "need better row renderers"): each update says what it is
// and what it changed, in one line; its JSON stays one click away.

/** One update's row: what it is ("started", "update"), and what it set, in short parts. */
export interface AcpRow {
  what: string;
  parts: string[];
}

const size = (n: number) => (n < 1024 ? n + " B" : (n / 1024).toFixed(1) + " KB");
const bytes = (v: unknown) => (v === undefined ? 0 : JSON.stringify(v).length);

/** u's row: tool_call is "started", tool_call_update "update"; then its status, title, kind, content, locations, input and output, those it carries. */
export function acpRow(u: any): AcpRow {
  const kind = u?.sessionUpdate ?? u?.update?.sessionUpdate;
  const x = u?.update && !u.sessionUpdate ? u.update : u;
  const what = kind === "tool_call" ? "started" : kind === "tool_call_update" ? "update" : String(kind ?? "update");
  const parts: string[] = [];
  if (typeof x?.status === "string") parts.push(x.status);
  if (typeof x?.title === "string" && x.title) parts.push("title " + JSON.stringify(x.title.length > 60 ? x.title.slice(0, 59) + "…" : x.title));
  if (typeof x?.kind === "string" && x.kind) parts.push(x.kind);
  if (Array.isArray(x?.content) && x.content.length) {
    const by: Record<string, number> = {};
    for (const c of x.content) by[c?.type ?? "?"] = (by[c?.type ?? "?"] ?? 0) + 1;
    parts.push(Object.entries(by).map(([t, n]) => (n > 1 ? `${n} ${t}` : t)).join(", ") + " · " + size(bytes(x.content)));
  }
  if (Array.isArray(x?.locations) && x.locations.length) parts.push(x.locations.length === 1 ? "1 location" : `${x.locations.length} locations`);
  if (x?.rawInput !== undefined) parts.push("input " + size(bytes(x.rawInput)));
  if (x?.rawOutput !== undefined) parts.push("output " + size(bytes(x.rawOutput)));
  if (!parts.length) parts.push("no fields");
  return { what, parts };
}
