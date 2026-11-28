// @iodesystems/dun-mcp: call a dun session's MCP tools.
import { pathToFileURL } from "node:url";
import { callTool, request } from "./runtime.js";

export * from "./runtime.js";

/** Call a tool with no generated binding. */
export function call(server, tool, args = {}, opts = {}) {
  return callTool(server, tool, args, undefined, opts);
}

/** The session's servers: [{id, state, auth, tools, tools_hash?, error?}]. */
export async function listServers(opts = {}) {
  return (await request("mcp.servers", {}, opts)).servers;
}

/** A server's tools: {server, tools_hash, tools, off?}. */
export function tools(server, opts = {}) {
  return request("mcp.tools", { server }, opts);
}

/**
 * Generate (if needed) and import a server's module via mcp.bindings.
 * Use when "@iodesystems/dun-mcp/servers/<name>" is not linked yet.
 */
export async function load(server, opts = {}) {
  const b = await request("mcp.bindings", { server, lang: "ts" }, opts);
  return import(pathToFileURL(b.path).href);
}

/**
 * servers() lists the servers. servers(name) imports that server's module:
 * the session-linked "@iodesystems/dun-mcp/servers/<name>", else load(name).
 */
export async function servers(name, opts = {}) {
  if (name === undefined) return listServers(opts);
  if (!/^[A-Za-z0-9_.-]+$/.test(name) || name.startsWith(".")) {
    throw new TypeError(`bad server name: ${JSON.stringify(name)}`);
  }
  try {
    return await import(`@iodesystems/dun-mcp/servers/${name}`);
  } catch (e) {
    if (e?.code !== "ERR_MODULE_NOT_FOUND" && e?.code !== "ERR_PACKAGE_PATH_NOT_EXPORTED") throw e;
    return load(name, opts);
  }
}
