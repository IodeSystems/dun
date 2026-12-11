// A session's state, folded from ACP's session/update notifications (and
// the gateway's _dunacp/ ones). Pure, so it can be tested and replayed.

export type Item =
  | { kind: "user" | "agent" | "thought"; text: string }
  | { kind: "tool"; id: string }
  | { kind: "note"; text: string };

export interface ToolCall {
  id: string;
  title: string;
  kind?: string;
  status: string; // pending, in_progress, completed, failed
  content: string[]; // text, diffs and terminals, rendered to text
  locations: { path: string; line?: number }[];
}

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
}

export interface Ask {
  method: string;
  params: any;
  answer: (result: any) => void;
}

export type Status = "idle" | "working" | "waiting" | "disconnected" | "ended";

export interface Session {
  id: string;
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
  connected: boolean;
  ended?: string;
  ask?: Ask;
}

export function newSession(id: string, agent: string, cwd: string): Session {
  return { id, agent, cwd, items: [], tools: {}, plan: [], modes: [], commands: [], working: false, connected: true };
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

function toolContent(c: any): string {
  if (!c) return "";
  if (c.type === "content") return blockText(c.content);
  if (c.type === "diff") {
    const oldN = (c.oldText ?? "").split("\n").length;
    const newN = (c.newText ?? "").split("\n").length;
    return `${c.path}: ${c.oldText == null ? "new file, " + newN + " lines" : oldN + " → " + newN + " lines"}`;
  }
  if (c.type === "terminal") return `[terminal ${c.terminalId}]`;
  return "";
}

/** Appends a chunk, joining it to the last item when it is of the same kind. */
function chunk(s: Session, kind: "user" | "agent" | "thought", text: string): Session {
  const last = s.items[s.items.length - 1];
  if (last && last.kind === kind) {
    const items = s.items.slice(0, -1);
    items.push({ kind, text: last.text + text });
    return { ...s, items };
  }
  return { ...s, items: [...s.items, { kind, text }] };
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
        content: (u.content ?? []).map(toolContent).filter(Boolean),
        locations: u.locations ?? [],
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
        content: u.content ? u.content.map(toolContent).filter(Boolean) : old.content,
        locations: u.locations ?? old.locations,
      };
      const seen = s.tools[t.id];
      return { ...s, tools: { ...s.tools, [t.id]: t }, items: seen ? s.items : [...s.items, { kind: "tool", id: t.id }] };
    }
    case "plan":
      return { ...s, plan: u.entries ?? [] };
    case "available_commands_update":
      return { ...s, commands: u.availableCommands ?? [] };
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
