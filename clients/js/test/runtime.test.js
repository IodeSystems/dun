import { test } from "node:test";
import assert from "node:assert/strict";
import net from "node:net";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as rt from "../runtime.js";
import * as pkg from "../index.js";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "../../..");
const callsDir = path.join(root, "internal/mcpx/testdata/calls");
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "dunmcp-"));
let n = 0;
const all = [];

/** Fake server: answers every connection with reply(request) and records the request lines. */
async function fake(reply) {
  const sock = path.join(tmp, `s${n++}.sock`);
  const seen = [];
  const srv = net.createServer((c) => {
    let buf = "";
    c.on("data", (b) => {
      buf += b;
      if (!buf.includes("\n")) return;
      const req = JSON.parse(buf.split("\n")[0]);
      seen.push(req);
      const rep = reply(req);
      if (rep !== undefined) c.end(JSON.stringify(rep) + "\n");
    });
    c.on("error", () => {});
  });
  await new Promise((r) => srv.listen(sock, r));
  all.push(srv);
  return { sock, seen, close: () => { srv.close(); srv.closeAllConnections?.(); } };
}

function setEnv(env) {
  for (const k of ["DUN_CTL", "DUN_SESSION", "DUN_SESSION_TOKEN", "DUN_MCP_SOCK", "DUN_MCP_TOKEN", "DUN_HOME"]) delete process.env[k];
  Object.assign(process.env, env);
}

const norm = (r) => {
  const o = JSON.parse(JSON.stringify(r));
  delete o.id;
  delete o.timeout_ms;
  if (o.params && o.params.args && Object.keys(o.params.args).length === 0) delete o.params.args;
  if (o.params && Object.keys(o.params).length === 0) delete o.params;
  return o;
};

for (const f of fs.readdirSync(callsDir).filter((f) => f.endsWith(".json")).sort()) {
  const fx = JSON.parse(fs.readFileSync(path.join(callsDir, f), "utf8"));
  test(`fixture ${f}`, async () => {
    const env = { ...fx.env };
    let srv;
    if (fx.socket !== "none") {
      srv = await fake((req) => ({ ...fx.reply, id: req.id }));
      if (fx.socket === "session") env.DUN_CTL = srv.sock;
      else env.DUN_MCP_SOCK = srv.sock;
    } else {
      env.DUN_HOME = path.join(tmp, "nonexistent");
    }
    setEnv(env);
    rt._resetWarnings();
    let exit = 0;
    let result;
    const p = fx.request?.params ?? {};
    try {
      switch (fx.request?.method ?? "mcp.call") {
        case "mcp.call":
          result = await rt.callTool(p.server, p.tool, p.args, p.hash, {
            outDir: p.out_dir, inlineMax: p.inline_max, workspace: p.workspace,
            timeoutMs: fx.request?.timeout_ms,
          });
          break;
        case "mcp.servers": case "mcp.tools": case "mcp.bindings": case "nope": default:
          result = await rt.request(fx.request.method, p, { timeoutMs: fx.request.timeout_ms });
      }
    } catch (e) {
      assert.ok(e instanceof rt.McpError, `McpError expected, got ${e}`);
      exit = e.exit;
      if (fx.reply?.error) assert.equal(e.remoteCode ?? e.code, fx.reply.error.code);
      if (fx.reply?.error?.data) assert.deepEqual(e.data, fx.reply.error.data);
      if (e instanceof rt.ToolError) result = e.result;
    }
    assert.equal(exit, fx.exit, `${f}: exit`);
    if (srv) {
      assert.equal(srv.seen.length, 1);
      assert.deepEqual(norm(srv.seen[0]), norm(fx.request));
      assert.equal(typeof srv.seen[0].timeout_ms, "number");
      srv.close();
    }
    if (fx.reply?.result && fx.request.method === "mcp.call") {
      assert.deepEqual(result.content, fx.reply.result.content);
      assert.equal(result.isError, !!fx.reply.result.is_error);
    }
  });
}

test("error classes carry code and data", async () => {
  const srv = await fake((r) => ({ v: 1, id: r.id, error: { message: "m", code: "needs_login", data: { server: "j", login: "dun mcp login j" } } }));
  setEnv({ DUN_CTL: srv.sock, DUN_SESSION_TOKEN: "t" });
  await assert.rejects(rt.callTool("j", "t", {}), (e) => e instanceof rt.NeedsLoginError && e instanceof rt.McpError && e.code === "needs_login" && e.data.login === "dun mcp login j" && e.exit === 3);
  srv.close();
});

test("unknown code is internal; newer v is refused", async () => {
  let rep = { v: 1, error: { message: "x", code: "brand_new" } };
  const srv = await fake((r) => ({ ...rep, id: r.id }));
  setEnv({ DUN_CTL: srv.sock });
  await assert.rejects(rt.callTool("s", "t"), (e) => e instanceof rt.InternalError && e.remoteCode === "brand_new");
  rep = { v: 2, error: { message: "newer", code: "stale" } };
  await assert.rejects(rt.callTool("s", "t"), (e) => e instanceof rt.InternalError && /newer/.test(e.message));
  srv.close();
});

test("session envelope: token, session, timeout_ms, hash", async () => {
  const srv = await fake((r) => ({ v: 1, id: r.id, result: { content: [{ type: "text", text: "a" }, { type: "text", text: "b" }], is_error: false } }));
  setEnv({ DUN_CTL: srv.sock, DUN_SESSION_TOKEN: "tk", DUN_SESSION: "s9" });
  const r = await rt.callTool("srv", "tl", { a: 1 }, "h1", { timeoutMs: 7000 });
  assert.equal(r.text, "a\nb");
  assert.deepEqual(srv.seen[0], { id: srv.seen[0].id, method: "mcp.call", token: "tk", session: "s9", params: { server: "srv", tool: "tl", args: { a: 1 }, hash: "h1" }, timeout_ms: 7000 });
  srv.close();
});

test("untyped returns the Result; typed without structured falls back to it", async () => {
  const srv = await fake((r) => ({ v: 1, id: r.id, result: { content: [], structured: { x: 1 }, is_error: false } }));
  setEnv({ DUN_CTL: srv.sock });
  assert.deepEqual((await rt.callTool("s", "t", {}, undefined, { typed: false })).structured, { x: 1 });
  assert.deepEqual((await rt.callTool("s", "t")).structured, { x: 1 });
  srv.close();
  const s2 = await fake((r) => ({ v: 1, id: r.id, result: { content: [], is_error: false } }));
  setEnv({ DUN_CTL: s2.sock });
  const r = await rt.callTool("s", "t", {}, undefined, { typed: true });
  assert.equal(r.isError, false);
  assert.ok("content" in r);
  s2.close();
});

test("structured content is returned when present", async () => {
  const srv = await fake((r) => ({ v: 1, id: r.id, result: { content: [], structured: { x: 1 }, is_error: false } }));
  setEnv({ DUN_CTL: srv.sock });
  assert.deepEqual(await rt.callTool("s", "t", {}, undefined, { typed: true }), { x: 1 });
  srv.close();
});

test("DUN_CTL set but dead: NoSocketError, no fall through to dund", async () => {
  const dund = await fake((r) => ({ v: 1, id: r.id, result: { servers: [] } }));
  setEnv({ DUN_CTL: path.join(tmp, "dead.sock"), DUN_MCP_SOCK: dund.sock });
  await assert.rejects(rt.request("mcp.servers", {}), (e) => e instanceof rt.NoSocketError && e.exit === 4);
  assert.equal(dund.seen.length, 0);
  dund.close();
});

test("dund socket in a dir others may write: NoSocketError, no token sent", async () => {
  const d = fs.mkdtempSync(path.join(tmp, "open-"));
  const sock = path.join(d, "mcp.sock");
  const seen = [];
  const srv = net.createServer((c) => {
    c.on("data", (b) => { seen.push(String(b)); c.end(JSON.stringify({ v: 1, id: 1, result: { servers: [] } }) + "\n"); });
    c.on("error", () => {});
  });
  await new Promise((r) => srv.listen(sock, r));
  try {
    fs.chmodSync(d, 0o777);
    setEnv({ DUN_MCP_SOCK: sock, DUN_MCP_TOKEN: "persontoken" });
    await assert.rejects(rt.request("mcp.servers", {}), (e) => e instanceof rt.NoSocketError && /writable by others/.test(e.message));
    assert.equal(seen.length, 0);
    fs.chmodSync(d, 0o1777); // sticky (/tmp): taken
    await rt.request("mcp.servers", {});
    assert.equal(seen.length, 1);
  } finally {
    fs.chmodSync(d, 0o700);
    srv.close();
  }
});

test("stale warns once per tool", async () => {
  const srv = await fake((r) => ({ v: 1, id: r.id, result: { content: [], is_error: false, stale: true, hash: "n" } }));
  setEnv({ DUN_CTL: srv.sock });
  rt._resetWarnings();
  const warns = [];
  const orig = console.warn;
  console.warn = (m) => warns.push(m);
  try {
    await rt.callTool("gh", "a", {}, "old");
    await rt.callTool("gh", "a", {}, "old");
    await rt.callTool("gh", "b", {}, "old");
  } finally {
    console.warn = orig;
  }
  assert.equal(warns.length, 2);
  assert.match(warns[0], /dun_mcp: gh\.a changed since this binding was made; regenerate/);
  srv.close();
});

test("servers(), tools(), call()", async () => {
  const srv = await fake((r) => {
    if (r.method === "mcp.servers") return { v: 1, id: r.id, result: { servers: [{ id: "gh" }] } };
    if (r.method === "mcp.tools") return { v: 1, id: r.id, result: { server: r.params.server, tools_hash: "h", tools: [] } };
    return { v: 1, id: r.id, result: { content: [{ type: "text", text: "ok" }], is_error: false } };
  });
  setEnv({ DUN_CTL: srv.sock });
  assert.deepEqual(await pkg.servers(), [{ id: "gh" }]);
  assert.equal((await pkg.tools("gh")).tools_hash, "h");
  assert.equal((await pkg.call("gh", "t", {})).text, "ok");
  await assert.rejects(pkg.servers("../evil"), TypeError);
  srv.close();
});

test("load() imports the module mcp.bindings names (golden everything.js)", async () => {
  // A scratch package dir with node_modules/@iodesystems/dun-mcp -> this package,
  // so the generated module's runtime import resolves as in a session.
  const pk = path.join(tmp, "lib");
  fs.mkdirSync(path.join(pk, "node_modules/@iodesystems"), { recursive: true });
  fs.symlinkSync(path.resolve(here, ".."), path.join(pk, "node_modules/@iodesystems/dun-mcp"));
  const mod = path.join(pk, "everything.js");
  fs.copyFileSync(path.join(root, "internal/mcpx/gen/ts/testdata/everything.js.golden"), mod);
  const srv = await fake((r) => {
    if (r.method === "mcp.bindings") return { v: 1, id: r.id, result: { server: "everything", lang: "ts", tools_hash: "h", path: mod, import: "x", generator: "g" } };
    return { v: 1, id: r.id, result: { content: [{ type: "text", text: "hi" }], is_error: false } };
  });
  setEnv({ DUN_CTL: srv.sock });
  const m = await pkg.load("everything");
  const r = await m.echo({ message: "hi" });
  assert.equal(r.text, "hi");
  const call = srv.seen.find((q) => q.method === "mcp.call");
  assert.equal(call.params.server, "everything");
  assert.equal(call.params.tool, "echo");
  assert.match(call.params.hash, /^[0-9a-f]{64}$/);
  assert.equal(m.McpError, rt.McpError); // one runtime instance
  srv.close();
});

test.after(() => {
  for (const s of all) { s.close(); s.closeAllConnections?.(); }
  fs.rmSync(tmp, { recursive: true, force: true });
});

import { spawnSync } from "node:child_process";

test("register.mjs: a script anywhere imports the bare specifier (NODE_OPTIONS --import)", () => {
  const lib = fs.mkdtempSync(path.join(tmp, "nodelib-"));
  const pkg = path.join(lib, "node/@iodesystems/dun-mcp");
  fs.mkdirSync(path.join(pkg, "servers"), { recursive: true });
  for (const f of ["package.json", "runtime.js", "index.js", "register.mjs", "hooks.mjs"]) {
    fs.copyFileSync(path.join(here, "..", f), path.join(pkg, f));
  }
  fs.writeFileSync(path.join(pkg, "servers/foo.js"), 'import { callTool } from "@iodesystems/dun-mcp/runtime";\nexport const name = typeof callTool;\n');
  const other = fs.mkdtempSync(path.join(tmp, "script-"));
  fs.writeFileSync(path.join(other, "s.mjs"),
    'import { call } from "@iodesystems/dun-mcp";\nimport * as r from "@iodesystems/dun-mcp/runtime";\n' +
    'import * as foo from "@iodesystems/dun-mcp/servers/foo";\n' +
    'const m = await import("@iodesystems/dun-mcp"); const s = await m.servers("foo");\n' +
    'console.log(typeof call, typeof r.callTool, foo.name, s.name);\n');
  const env = { ...process.env, NODE_OPTIONS: `--import ${path.join(pkg, "register.mjs")}` };
  const r = spawnSync(process.execPath, [path.join(other, "s.mjs")], { env, encoding: "utf8" });
  assert.equal(r.status, 0, r.stderr);
  assert.equal(r.stdout.trim(), "function function function function");
  // without the hook it fails
  const bad = spawnSync(process.execPath, [path.join(other, "s.mjs")], { encoding: "utf8" });
  assert.notEqual(bad.status, 0);
});
