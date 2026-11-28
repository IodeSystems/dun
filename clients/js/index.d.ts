import type { CallOptions, Result } from "./runtime.js";
export * from "./runtime.js";

export interface ServerInfo {
  id: string;
  state: "running" | "starting" | "stopped" | "off" | "failed" | "missing";
  auth: { state: "none" | "ok" | "needs_login" | "login_pending"; detail?: string };
  tools: number;
  tools_hash?: string;
  error?: string;
}
export interface ToolInfo {
  name: string;
  title?: string;
  description: string;
  input_schema: unknown;
  output_schema?: unknown;
  annotations?: unknown;
  hash: string;
}
export interface ToolList { server: string; tools_hash: string; tools: ToolInfo[]; off?: string[] }
type Opts = Pick<CallOptions, "timeoutMs">;

export declare function call(server: string, tool: string, args?: object, opts?: CallOptions): Promise<Result | unknown>;
export declare function listServers(opts?: Opts): Promise<ServerInfo[]>;
export declare function tools(server: string, opts?: Opts): Promise<ToolList>;
export declare function load(server: string, opts?: Opts): Promise<any>;
export declare function servers(): Promise<ServerInfo[]>;
export declare function servers(name: string, opts?: Opts): Promise<any>;
