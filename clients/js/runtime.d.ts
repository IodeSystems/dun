export declare const PROTOCOL_VERSION: 1;

export interface FileInfo { path: string; mime: string; bytes: number }

export interface Result {
  /** The text blocks, joined by newlines. */
  text: string;
  /** MCP content blocks as sent (large payloads spilled to files carry `path`). */
  content: unknown[];
  structured?: unknown;
  files: FileInfo[];
  isError: boolean;
  /** The tool's current hash. */
  hash?: string;
  stale?: true;
}

export interface CallOptions {
  /** Wait limit in ms (default 120000, max 30 min on the server). */
  timeoutMs?: number;
  /** Absolute directory both sides see: images and large text are written there. */
  outDir?: string;
  inlineMax?: number;
  /** dund socket only: the project directory (default: the working directory). */
  workspace?: string;
  /** The tool has an outputSchema: resolve with its structured content when the server sent some, else the Result. Default false: always the Result. */
  typed?: boolean;
}

export declare class McpError extends Error {
  constructor(message: string, code?: string, data?: unknown);
  readonly code: string;
  readonly data: unknown;
  /** The exit code a command line returns for this error. */
  readonly exit: number;
  remoteCode?: string;
}
export declare class BadRequestError extends McpError {}
export declare class NotAllowedError extends McpError {}
export declare class UnknownServerError extends McpError {}
export declare class UnknownToolError extends McpError {}
export declare class ToolOffError extends McpError {}
export declare class InvalidArgsError extends McpError {}
export declare class StaleError extends McpError {}
export declare class NeedsLoginError extends McpError {}
export declare class UnavailableError extends McpError {}
export declare class UpstreamError extends McpError {}
export declare class McpTimeoutError extends McpError {}
export declare class TooLargeError extends McpError {}
export declare class InternalError extends McpError {}
/** Client side only: no session socket and no dund mcp socket (exit 4). */
export declare class NoSocketError extends McpError {}
/** The tool ran and answered isError (exit 1). */
export declare class ToolError extends McpError { result: Result }

export interface Target { kind: "session" | "dund"; sock: string; token: string; session?: string }
/** Throws NoSocketError when dund's socket is another user's (notMine). */
export declare function resolveSocket(env?: NodeJS.ProcessEnv): Target | null;
/** Why a token must not go to sock: another user's socket or dir ("" when it may). */
export declare function notMine(sock: string): string;
export declare function request(
  method: string,
  params: Record<string, unknown>,
  opts?: { timeoutMs?: number; env?: NodeJS.ProcessEnv },
): Promise<any>;
export declare function callTool(
  server: string,
  tool: string,
  args?: object,
  toolHash?: string,
  opts?: CallOptions,
): Promise<Result | unknown>;
export declare function _resetWarnings(): void;
