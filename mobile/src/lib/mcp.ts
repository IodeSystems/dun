// Adding an MCP server: the spec the engine's `/mcp add` takes, built as the
// TUI's form builds it (cmd/dun mcpform.go: mcpFormSpec, mcpIDOK).

/** A server's mode: scripted (bash reaches it through mcpx; the default) or direct (its tools also in the model's list). */
export type Placement = 'scripted' | 'direct';

export type ServerSpec = {
  id: string;
  url?: string;
  bearer?: string;
  command?: string;
  args?: string[];
  via?: 'direct';
};

/** What each mode costs — said where the choice is made. */
export const placementNote: Record<Placement, string> = {
  scripted: 'Scripted: bash reaches its tools through mcpx; no tool schemas in every request.',
  direct: "Direct: its tools are also in the model's list; each tool's schema rides every request.",
};

/** One tool of a server, as the engine's mcp_tools event lists it (proto.McpTool). */
export type McpTool = {
  name: string;
  description?: string;
  schema?: string;
  tokens: number;
  enabled: boolean;
  hiddenBy?: string;
};
export type McpTools = { server: string; tools: McpTool[] };

/** "3 of 5 on · ~1.2k tokens": what the enabled tools cost in every request. */
export function toolsSummary(t: McpTools): string {
  const on = t.tools.filter((x) => x.enabled);
  return `${on.length} of ${t.tools.length} on · ~${kTokens(on.reduce((n, x) => n + x.tokens, 0))} tokens`;
}

export function kTokens(n: number): string {
  return n >= 1000 ? (n / 1000).toFixed(1) + 'k' : String(n);
}

/** The control action that flips one tool (control "mcptools"). */
export function toggleAction(server: string, tool: McpTool): string {
  return `toggle ${server} ${tool.name} ${tool.enabled ? 'off' : 'on'}`;
}

/** The server a typed "/mcp tools <id>" asks for, or null. */
export function toolsRequest(line: string): string | null {
  const m = /^\/?mcp\s+tools\s+(\S+)\s*$/i.exec(line.trim());
  return m ? (m[1] ?? null) : null;
}

/** An id is lowercase letters, digits, - and _: it prefixes the server's tools. */
export function mcpIdOk(id: string): boolean {
  return /^[a-z0-9][a-z0-9_-]{0,31}$/.test(id);
}

/** A URL is an HTTP server (a bearer applies); anything else is a command. */
export function mcpSpec(id: string, target: string, bearer: string, placement: Placement = 'scripted'): ServerSpec {
  const t = target.trim();
  const spec: ServerSpec = { id: id.trim() };
  if (/^https?:\/\//.test(t)) {
    spec.url = t;
    if (bearer.trim()) spec.bearer = bearer.trim();
  } else {
    const [command, ...args] = t.split(/\s+/).filter(Boolean);
    if (command) spec.command = command;
    if (args.length) spec.args = args;
  }
  if (placement === 'direct') spec.via = 'direct';
  return spec;
}
