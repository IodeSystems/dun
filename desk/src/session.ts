// A session's state, folded from ACP's session/update notifications (and
// the gateway's _dunacp/ ones). Pure, so it can be tested and replayed.

import { sessionKey } from "./hosts";

export type Item =
  | { kind: "user" | "agent" | "thought"; text: string }
  | { kind: "tool"; id: string }
  | { kind: "note"; text: string };

export interface ToolCall {
  id: string;
  title: string;
  kind?: string;
  status: string; // pending, in_progress, completed, failed
  content: ToolPart[]; // what the call produced: text, edits, terminals
  locations: { path: string; line?: number }[];
  rawInput?: any; // the agent's own input to the tool (a command, a pattern)
}

/** One piece of a tool call's content (ACP ToolCallContent), kept whole. */
export type ToolPart =
  | { type: "text"; text: string }
  | { type: "diff"; path: string; oldText: string | null; newText: string }
  | { type: "terminal"; terminalId: string };

export interface PlanEntry {
  content: string;
  status: string; // pending, in_progress, completed
  priority?: string;
}

export interface Mode {
  id: string;
  name: string;
  description?: string;
}

export interface Command {
  name: string;
  description?: string;
  hint?: string; // what to type after it, when it takes input
}

/** ACP's AvailableCommand as the desk keeps it. */
export function toCommand(c: any): Command | null {
  if (!c || typeof c.name !== "string" || !c.name) return null;
  const hint = c.input?.hint ?? c.input?.unstructured?.hint;
  return { name: c.name.replace(/^\//, ""), description: typeof c.description === "string" ? c.description : undefined, hint: typeof hint === "string" && hint ? hint : undefined };
}

export interface Ask {
  method: string;
  params: any;
  answer: (result: any) => void;
}

export type Status = "idle" | "working" | "waiting" | "disconnected" | "ended";

export interface Session {
  id: string; // the agent's session id
  key: string; // the desk's: host, agent and id (hosts.ts sessionKey)
  host: string; // where its agent runs
  workspace: string; // where its files are (store.ts Win); equal to host today
  agent: string;
  cwd: string;
  title?: string;
  items: Item[];
  tools: Record<string, ToolCall>;
  plan: PlanEntry[];
  modes: Mode[];
  mode?: string;
  commands: Command[];
  working: boolean;
  turnEnded?: boolean; // the last prompt finished: the next chunk is a new message
  connected: boolean;
  ended?: string;
  ask?: Ask;
}

export function newSession(id: string, agent: string, cwd: string, host = "", workspace = host): Session {
  return { id, key: sessionKey(host, agent, id), host, workspace, agent, cwd, items: [], tools: {}, plan: [], modes: [], commands: [], working: false, connected: true };
}

export function status(s: Session): Status {
  if (s.ended) return "ended";
  if (!s.connected) return "disconnected";
  if (s.ask) return "waiting";
  return s.working ? "working" : "idle";
}

function blockText(b: any): string {
  if (!b || typeof b !== "object") return "";
  switch (b.type) {
    case "text": {
      // A file attached as text (attach.ts) is named, not shown whole.
      const m = /^<attachment name="([^"]*)">\n[\s\S]*\n<\/attachment>$/.exec(b.text ?? "");
      return m ? "\n📎 " + m[1] : (b.text ?? "");
    }
    case "image":
      return "\n📎 image";
    case "audio":
      return "[audio]";
    case "resource_link":
      return `[${b.name ?? b.uri}]`;
    case "resource":
      // A file the person attached is named, not shown whole.
      if (typeof b.resource?.uri === "string" && b.resource.uri.startsWith("attachment:///")) {
        return "\n📎 " + decodeURIComponent(b.resource.uri.slice("attachment:///".length));
      }
      return b.resource?.text ?? `[${b.resource?.uri ?? "resource"}]`;
    default:
      return "";
  }
}

/** A tool call content item as a part, or null when it says nothing. */
export function toolPart(c: any): ToolPart | null {
  if (!c) return null;
  if (c.type === "content") {
    const text = blockText(c.content);
    return text ? { type: "text", text } : null;
  }
  if (c.type === "diff") return { type: "diff", path: c.path ?? "", oldText: c.oldText ?? null, newText: c.newText ?? "" };
  if (c.type === "terminal") return { type: "terminal", terminalId: String(c.terminalId ?? "") };
  return null;
}

const parts = (cs: any[]): ToolPart[] => cs.map(toolPart).filter((p): p is ToolPart => !!p);

/** A tool call's content as one line of text (previews). */
export function partText(p: ToolPart): string {
  if (p.type === "text") return p.text;
  if (p.type === "diff") return `${p.path}: ${p.oldText === null ? "new file" : "edited"}`;
  return "terminal";
}

/** Appends a chunk, joining it to the last item when it is of the same kind. */
function chunk(s: Session, kind: "user" | "agent" | "thought", text: string): Session {
  const last = s.items[s.items.length - 1];
  if (last && last.kind === kind && !s.turnEnded) {
    const items = s.items.slice(0, -1);
    items.push({ kind, text: last.text + text });
    return { ...s, items };
  }
  return { ...s, items: [...s.items, { kind, text }], turnEnded: false };
}

/** A prompt's turn ended: the next chunk starts a message of its own, so
 *  two prompts with no answer between them are two bubbles. */
export function endTurn(s: Session): Session {
  return { ...s, working: false, turnEnded: true };
}

/** A note in the conversation (the gateway's, such as a session restored
 * from its log); the next chunk starts a new message. */
export function addNote(s: Session, text: string): Session {
  return { ...s, items: [...s.items, { kind: "note", text }], turnEnded: true };
}

/** Folds one session/update's `update` into s. */
export function applyUpdate(s: Session, u: any): Session {
  switch (u?.sessionUpdate) {
    case "user_message_chunk":
      return chunk(s, "user", blockText(u.content));
    case "agent_message_chunk":
      return chunk(s, "agent", blockText(u.content));
    case "agent_thought_chunk":
      return chunk(s, "thought", blockText(u.content));
    case "tool_call": {
      const t: ToolCall = {
        id: u.toolCallId,
        title: u.title ?? "tool",
        kind: u.kind,
        status: u.status ?? "pending",
        content: parts(u.content ?? []),
        locations: u.locations ?? [],
        rawInput: u.rawInput,
      };
      const seen = s.tools[t.id];
      return { ...s, tools: { ...s.tools, [t.id]: t }, items: seen ? s.items : [...s.items, { kind: "tool", id: t.id }] };
    }
    case "tool_call_update": {
      const old = s.tools[u.toolCallId] ?? { id: u.toolCallId, title: "tool", status: "pending", content: [], locations: [] };
      const t: ToolCall = {
        ...old,
        title: u.title ?? old.title,
        kind: u.kind ?? old.kind,
        status: u.status ?? old.status,
        content: u.content ? parts(u.content) : old.content,
        locations: u.locations ?? old.locations,
        rawInput: u.rawInput ?? old.rawInput,
      };
      const seen = s.tools[t.id];
      return { ...s, tools: { ...s.tools, [t.id]: t }, items: seen ? s.items : [...s.items, { kind: "tool", id: t.id }] };
    }
    case "plan":
      return { ...s, plan: u.entries ?? [] };
    case "available_commands_update":
      return { ...s, commands: (u.availableCommands ?? []).map(toCommand).filter((c: Command | null): c is Command => !!c) };
    case "current_mode_update":
      return { ...s, mode: u.currentModeId };
    case "session_info_update":
      return { ...s, title: u.title ?? s.title };
    default:
      return s;
  }
}

/** Takes in session/new's or session/load's result. */
export function applyInfo(s: Session, info: any): Session {
  const modes = info?.modes;
  return modes ? { ...s, modes: modes.availableModes ?? [], mode: modes.currentModeId } : s;
}
