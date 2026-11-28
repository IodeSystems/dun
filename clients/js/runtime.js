// @iodesystems/dun-mcp runtime: mcpx wire protocol v1 (docs/mcpx-protocol.md).
// One JSON line per connection over a unix socket. No dependencies.
import net from "node:net";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import crypto from "node:crypto";

export const PROTOCOL_VERSION = 1;

const DEFAULT_TIMEOUT_MS = { "mcp.servers": 10_000, "mcp.tools": 60_000, "mcp.bindings": 60_000, "mcp.call": 120_000 };
const GRACE_MS = 10_000; // the client waits this long past timeout_ms for the server's own timeout reply
const MAX_REPLY = 128 * 1024 * 1024;

export class McpError extends Error {
  /** @param {string} message @param {string} code @param {unknown} [data] */
  constructor(message, code = "internal", data = undefined) {
    super(message);
    this.name = new.target.name;
    this.code = code;
    this.data = data;
  }
  /** The exit code a command line returns for this error. */
  get exit() {
    return EXIT[this.code] ?? 1;
  }
}

const EXIT = {
  bad_request: 2, unknown_server: 2, unknown_tool: 2, invalid_args: 2, stale: 2,
  needs_login: 3, no_socket: 4,
};

function sub(name, code) {
  return { [name]: class extends McpError { constructor(m, c = code, d) { super(m, c, d); } } }[name];
}
export const BadRequestError = sub("BadRequestError", "bad_request");
export const NotAllowedError = sub("NotAllowedError", "not_allowed");
export const UnknownServerError = sub("UnknownServerError", "unknown_server");
export const UnknownToolError = sub("UnknownToolError", "unknown_tool");
export const ToolOffError = sub("ToolOffError", "tool_off");
export const InvalidArgsError = sub("InvalidArgsError", "invalid_args");
export const StaleError = sub("StaleError", "stale");
export const NeedsLoginError = sub("NeedsLoginError", "needs_login");
export const UnavailableError = sub("UnavailableError", "unavailable");
export const UpstreamError = sub("UpstreamError", "upstream");
export const McpTimeoutError = sub("McpTimeoutError", "timeout");
export const TooLargeError = sub("TooLargeError", "too_large");
export const InternalError = sub("InternalError", "internal");
/** Client side only: no session socket and no dund mcp socket. */
export const NoSocketError = sub("NoSocketError", "no_socket");
/** The tool ran and answered isError. `.result` is the Result. */
export const ToolError = sub("ToolError", "is_error");

const BY_CODE = {
  bad_request: BadRequestError, not_allowed: NotAllowedError, unknown_server: UnknownServerError,
  unknown_tool: UnknownToolError, tool_off: ToolOffError, invalid_args: InvalidArgsError,
  stale: StaleError, needs_login: NeedsLoginError, unavailable: UnavailableError,
  upstream: UpstreamError, timeout: McpTimeoutError, too_large: TooLargeError, internal: InternalError,
};

function errorFor(err) {
  const Cls = BY_CODE[err?.code] ?? InternalError; // an unknown code is internal
  const e = new Cls(String(err?.message ?? "error"), BY_CODE[err?.code] ? err.code : "internal", err?.data);
  if (!BY_CODE[err?.code] && err?.code) e.remoteCode = err.code;
  return e;
}

/** Where to connect: session socket first, else dund's mcp socket, else null. */
export function resolveSocket(env = process.env) {
  if (env.DUN_CTL) {
    // A model's environment must not reach the person's socket: no fallthrough.
    return { kind: "session", sock: env.DUN_CTL, token: env.DUN_SESSION_TOKEN ?? "", session: env.DUN_SESSION || undefined };
  }
  let sock = env.DUN_MCP_SOCK;
  if (!sock) {
    const home = env.DUN_HOME || path.join(os.homedir(), ".dun");
    sock = path.join(home, "mcp.sock");
    if (sock.length > 107) {
      const dir = env.XDG_RUNTIME_DIR || os.tmpdir();
      const sum = crypto.createHash("sha256").update(home).digest("hex").slice(0, 12);
      sock = path.join(dir, `mcp-${sum}.sock`);
    }
  }
  try {
    if (fs.existsSync(sock)) {
      const why = notMine(sock);
      if (why) throw new NoSocketError(`dund mcp socket ${sock}: ${why}`);
      return { kind: "dund", sock, token: env.DUN_MCP_TOKEN ?? "", session: undefined };
    }
  } catch (e) {
    if (e instanceof NoSocketError) throw e;
  }
  return null;
}

/**
 * Why the person's token must not go to sock ("" when it may): the socket is
 * another user's, or its directory is another user's or writable by others
 * without the sticky bit (another user could bind the path first).
 */
export function notMine(sock) {
  const st = fs.lstatSync(sock);
  if (!st.isSocket()) return "not a socket";
  const uid = process.getuid?.();
  if (uid === undefined) return "";
  if (st.uid !== uid) return "owned by another user";
  const d = fs.statSync(path.dirname(sock));
  if (d.uid !== uid && d.uid !== 0) return "its directory is another user's";
  if ((d.mode & 0o002) && !(d.mode & 0o1000)) return "its directory is writable by others";
  return "";
}

let nextId = 1;

/**
 * One request, one reply. Resolves with the reply's `result`; rejects with an McpError.
 * @param {string} method @param {object} params
 * @param {{timeoutMs?: number, env?: NodeJS.ProcessEnv}} [opts]
 */
export function request(method, params, opts = {}) {
  const env = opts.env ?? process.env;
  let target;
  try {
    target = resolveSocket(env);
  } catch (e) {
    return Promise.reject(e);
  }
  if (!target) {
    return Promise.reject(new NoSocketError("no socket: DUN_CTL is not set and dund's mcp socket does not exist"));
  }
  const timeoutMs = opts.timeoutMs ?? DEFAULT_TIMEOUT_MS[method] ?? 60_000;
  const id = nextId++;
  const p = { ...params };
  if (target.kind === "dund" && p.workspace === undefined) p.workspace = process.cwd();
  const env_ = { id, method, token: target.token, params: p, timeout_ms: timeoutMs };
  if (target.session) env_.session = target.session;
  const line = JSON.stringify(env_) + "\n";

  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    let done = false;
    const conn = net.createConnection(target.sock);
    const finish = (fn, v) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      conn.destroy();
      fn(v);
    };
    const timer = setTimeout(
      () => finish(reject, new McpTimeoutError(`${method}: no reply in ${Math.round(timeoutMs / 1000)}s`)),
      timeoutMs + GRACE_MS,
    );
    conn.on("connect", () => conn.write(line));
    conn.on("error", (e) => finish(reject, new NoSocketError(`no socket: ${target.sock}: ${e.message}`)));
    conn.on("data", (b) => {
      chunks.push(b);
      size += b.length;
      if (size > MAX_REPLY + 1) return finish(reject, new TooLargeError("reply over the reply limit", "too_large"));
      if (b.includes(10)) handle(Buffer.concat(chunks));
    });
    conn.on("end", () => {
      if (!done) handle(Buffer.concat(chunks));
    });
    function handle(buf) {
      const nl = buf.indexOf(10);
      const text = (nl < 0 ? buf : buf.subarray(0, nl)).toString("utf8");
      let rep;
      try {
        rep = JSON.parse(text);
      } catch {
        return finish(reject, new InternalError("unparseable reply"));
      }
      if (typeof rep.v === "number" && rep.v > PROTOCOL_VERSION) {
        const msg = rep.error?.message ?? "reply from a newer protocol version";
        return finish(reject, new InternalError(`${msg} (protocol v${rep.v}; this client knows v${PROTOCOL_VERSION})`));
      }
      if (rep.error) return finish(reject, errorFor(rep.error));
      finish(resolve, rep.result ?? {});
    }
  });
}

const warned = new Set();

/**
 * Text of a result's text blocks, joined by newlines.
 * @param {any[]} content
 */
function textOf(content) {
  return (content ?? [])
    .filter((b) => b && b.type === "text" && typeof b.text === "string")
    .map((b) => b.text)
    .join("\n");
}

/**
 * Call a tool. Resolves with a Result; with opts.typed (the tool has an
 * outputSchema) resolves with the structured content when the server sent some. Rejects with ToolError when the tool answered isError.
 * @param {string} server @param {string} tool @param {object} [args] @param {string} [toolHash]
 * @param {{timeoutMs?: number, outDir?: string, inlineMax?: number, workspace?: string, typed?: boolean}} [opts]
 */
export async function callTool(server, tool, args = {}, toolHash = undefined, opts = {}) {
  const params = { server, tool };
  if (args && Object.keys(args).length) params.args = args; // empty: absent, as in Python
  if (toolHash) params.hash = toolHash;
  if (opts.outDir) params.out_dir = opts.outDir;
  if (opts.inlineMax) params.inline_max = opts.inlineMax;
  if (opts.workspace) params.workspace = opts.workspace;
  const res = await request("mcp.call", params, { timeoutMs: opts.timeoutMs });

  if (res.stale) {
    const key = `${server}.${tool}`;
    if (!warned.has(key)) {
      warned.add(key);
      console.warn(`dun_mcp: ${key} changed since this binding was made; regenerate`);
    }
  }
  const result = {
    text: textOf(res.content),
    content: res.content ?? [],
    files: res.files ?? [],
    isError: !!res.is_error,
    hash: res.hash,
  };
  if (res.structured !== undefined) result.structured = res.structured;
  if (res.stale) result.stale = true;
  if (result.isError) {
    const e = new ToolError(result.text || `${server}.${tool} failed`, "is_error");
    e.result = result;
    throw e;
  }
  if (opts.typed && result.structured !== undefined) return result.structured;
  return result;
}

/** Forget which stale warnings were printed (tests). */
export function _resetWarnings() {
  warned.clear();
}
