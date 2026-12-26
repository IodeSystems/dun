// A tool call in plain words, for the side bar's line under a row
// (nav/model.ts lastToolLine; docs/product.md principle 12; docs/dun-acp.md
// "The side bar (as built)"): what it did as a short sentence, "Edited
// tools.go", "Ran go test", "Searched for budget", from its tool and its
// main argument, where the call's title is the bare tool and an argument
// ("file_edit: the plan", internal/acp/tools.go toolTitle). The tool names
// are dun's (internal/acp/tools.go toolKinds) and a few other agents'. A
// title_for_user, or a title already in words ("Proposed: …", "Read a.go"),
// is left as it is.

import type { ToolCall } from "../session";
import { commandOf } from "./argfmt";

/** A file's last part: "internal/acp/tools.go" is "tools.go"; a node's symbol ("a.go#F") is dropped. */
function base(p: string): string {
  const s = p.split("#")[0].replace(/\/+$/, "");
  return s.slice(s.lastIndexOf("/") + 1) || s;
}

/** A URL's host, "www." dropped; what it is, cut short, when it is not a URL. */
function hostOf(u: string): string {
  try {
    return new URL(u).host.replace(/^www\./, "") || u;
  } catch {
    return clip(u, 40);
  }
}

const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1).trimEnd() + "…" : s);

const OPS = new Set(["|", "||", "&&", ";", "&", ">", ">>", "<", "2>", "2>&1"]);

/**
 * What a command ran, in a word or two: its program and first argument,
 * up to a pipe or a list ("go test", "node --test"); a leading "cd dir &&"
 * is skipped, a program's path is its name. dunctl's plan commands update
 * the plan.
 */
function ranText(cmd: string): string {
  let ws = cmd.split("\n")[0].trim().split(/\s+/).filter(Boolean);
  if (ws[0] === "cd" && OPS.has(ws[2] ?? "")) ws = ws.slice(3);
  const end = ws.findIndex((w) => OPS.has(w));
  ws = (end < 0 ? ws : ws.slice(0, end)).slice(0, 2).map((w) => w.replace(/^['"]|['"]$/g, ""));
  if (!ws.length) return "Ran a command";
  if (ws[0].startsWith("/")) ws[0] = base(ws[0]);
  if (ws[0] === "dunctl" && ws[1] === "plan") return "Updated the plan";
  return "Ran " + clip(ws.join(" "), 40);
}

const file = (verb: string, plan: string, none: string) => (a: string) => (a === "the plan" || a === "$DUN_PLAN" ? plan : a ? `${verb} ${base(a)}` : none);
const read = file("Read", "Read the plan", "Read a file");
const edited = file("Edited", "Updated the plan", "Edited a file");
const wrote = file("Wrote", "Updated the plan", "Wrote a file");
const deleted = file("Deleted", "Updated the plan", "Deleted a file");
const moved = file("Moved", "Moved the plan", "Moved a file");
const searched = (q: string) => (q ? `Searched for ${clip(q, 40)}` : "Searched");
const fetched = (u: string) => (u ? `Read ${hostOf(u)}` : "Read a web page");
const ran = (c: string) => (c ? ranText(c) : "Ran a command");
const plan = () => "Updated the plan";

/** The verb table: a tool's name (lower case, an MCP server's prefix dropped) and what its call did. */
const verbs: Record<string, { say: (arg: string) => string; arg: "file" | "query" | "url" | "command" | "none" }> = {
  file_read: { say: read, arg: "file" },
  read: { say: read, arg: "file" },
  node_read: { say: read, arg: "file" },
  file_list: { say: (a) => (a ? `Listed ${base(a)}` : "Listed files"), arg: "file" },
  file_edit: { say: edited, arg: "file" },
  edit: { say: edited, arg: "file" },
  multiedit: { say: edited, arg: "file" },
  node_edit: { say: edited, arg: "file" },
  node_refactor: { say: edited, arg: "file" },
  file_write: { say: wrote, arg: "file" },
  write: { say: wrote, arg: "file" },
  file_delete: { say: deleted, arg: "file" },
  node_delete: { say: deleted, arg: "file" },
  file_move: { say: moved, arg: "file" },
  node_rename_file: { say: moved, arg: "file" },
  file_grep: { say: searched, arg: "query" },
  grep: { say: searched, arg: "query" },
  glob: { say: searched, arg: "query" },
  search: { say: searched, arg: "query" },
  node_query: { say: searched, arg: "query" },
  docs_search: { say: searched, arg: "query" },
  web_search: { say: searched, arg: "query" },
  websearch: { say: searched, arg: "query" },
  lookup: { say: searched, arg: "query" },
  bash: { say: ran, arg: "command" },
  exec: { say: ran, arg: "command" },
  shell: { say: ran, arg: "command" },
  eval: { say: () => "Ran code", arg: "none" },
  fetch: { say: fetched, arg: "url" },
  web_fetch: { say: fetched, arg: "url" },
  webfetch: { say: fetched, arg: "url" },
  plan_add: { say: plan, arg: "none" },
  plan_update: { say: plan, arg: "none" },
  plan_close: { say: plan, arg: "none" },
  todowrite: { say: plan, arg: "none" },
  todo_write: { say: plan, arg: "none" },
  plan_show: { say: () => "Read the plan", arg: "none" },
  recap: { say: () => "Wrote a recap", arg: "none" },
  asks: { say: () => "Read the asks", arg: "none" },
};

const toolName = (t: string) => {
  const s = t.toLowerCase();
  const i = s.lastIndexOf("__");
  return i >= 0 ? s.slice(i + 2) : s;
};

/** A title that is a tool's id and its argument ("file_edit: the plan", "bash: go test", "web_fetch"): dun's toolTitle's shape. */
const TITLE = /^([a-z][a-z0-9_]*(?:__[a-z0-9_]+)*)(?::\s+([\s\S]*))?$/;

/** A call's argument from its raw input, by what its tool takes; "" when it has none. */
function rawArg(r: any, kind: string, t: Pick<ToolCall, "kind" | "rawInput">): string {
  if (!r || typeof r !== "object") return "";
  const str = (...ks: string[]) => {
    for (const k of ks) if (typeof r[k] === "string" && r[k].trim()) return r[k].trim() as string;
    return "";
  };
  if (kind === "file") return str("file_path", "path", "file", "abs_path", "to", "node", "notebook_path");
  if (kind === "query") return str("query", "pattern", "q");
  if (kind === "url") return str("url", "uri");
  if (kind === "command") return commandOf(t) ?? "";
  return "";
}

/**
 * A tool call's title in plain words: a known tool's sentence (the verb
 * table), from its raw input's argument (else its title's); an unknown
 * tool's id with its underscores as spaces ("dun subproject: …"); a title
 * already in words as it is. One line.
 */
export function plainCall(t: Pick<ToolCall, "title" | "kind" | "rawInput" | "name">): string {
  const title = (t.title ?? "").trim();
  const m = TITLE.exec(title);
  const tool = t.name && verbs[toolName(t.name)] ? toolName(t.name) : m ? toolName(m[1]) : "";
  const v = verbs[tool];
  if (v) {
    const fromTitle = m && toolName(m[1]) === tool ? (m[2] ?? "").trim() : "";
    const arg = fromTitle === "the plan" ? fromTitle : rawArg(t.rawInput, v.arg, t) || fromTitle;
    return v.say(arg.split("\n")[0].trim());
  }
  return plainTitle(title);
}

/**
 * A title alone in plain words (a host's log row's line, which is only
 * that): a known tool's sentence, an unknown tool's id with its
 * underscores as spaces, else as it is.
 */
export function plainTitle(title: string): string {
  const s = title.trim();
  const m = TITLE.exec(s);
  if (!m) return s;
  const tool = toolName(m[1]);
  const v = verbs[tool];
  const arg = (m[2] ?? "").split("\n")[0].trim();
  if (v) return v.say(arg);
  if (!m[1].includes("_")) return s; // a word, not a tool's id ("done: …")
  const words = tool.replace(/_+/g, " ").trim();
  const said = words.charAt(0).toUpperCase() + words.slice(1);
  return arg ? `${said}: ${arg}` : said;
}
