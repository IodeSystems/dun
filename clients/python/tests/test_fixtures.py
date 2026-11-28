import base64
import glob
import json
import os
import shutil
import socketserver
import tempfile
import threading
import unittest
import warnings

import dun_mcp
from dun_mcp import _runtime

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
CALLS = os.path.join(ROOT, "internal", "mcpx", "testdata", "calls")
GOLDEN = os.path.join(ROOT, "internal", "mcpx", "gen", "python", "testdata")


class FakeServer:
    """One unix socket; answers each connection with `reply` (id patched)."""

    def __init__(self, path, reply, before=None):
        self.path, self.reply, self.before = path, reply, before
        self.requests = []
        outer = self

        class H(socketserver.StreamRequestHandler):
            def handle(self):
                req = json.loads(self.rfile.readline())
                outer.requests.append(req)
                if outer.before:
                    outer.before(req)
                rep = outer.reply(req) if callable(outer.reply) else dict(outer.reply)
                rep["id"] = req["id"]
                self.wfile.write(json.dumps(rep).encode() + b"\n")

        self.srv = socketserver.ThreadingUnixStreamServer(path, H)
        self.srv.daemon_threads = True
        threading.Thread(target=self.srv.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()

    def close(self):
        self.srv.shutdown()
        self.srv.server_close()


def norm(req):
    r = {k: v for k, v in req.items() if k not in ("id", "timeout_ms")}
    if not r.get("params"):
        r.pop("params", None)
    return r


def drive(method, params):
    """Make the client call a request's method with its params."""
    p = dict(params or {})
    if method == "mcp.servers":
        return dun_mcp.servers()
    if method == "mcp.tools":
        return dun_mcp.tools(p["server"])
    if method == "mcp.bindings":
        if p["lang"] != "python":
            return _runtime.request(method, p)  # no public API for other langs
        return dun_mcp.bindings(p["server"])
    if method == "mcp.call" and "tool" in p:
        return _runtime._call(p["server"], p["tool"], p.get("args"), p.get("hash"),
                              p.get("out_dir"), p.get("inline_max"))
    return _runtime.request(method, p)


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="dm")
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self._env = dict(os.environ)
        self.addCleanup(self._restore)
        _runtime._warned.clear()

    def _restore(self):
        os.environ.clear()
        os.environ.update(self._env)

    def replay(self, fx):
        for k in ("DUN_CTL", "DUN_SESSION", "DUN_SESSION_TOKEN", "DUN_MCP_TOKEN",
                  "DUN_MCP_SOCK", "DUN_HOME"):
            os.environ.pop(k, None)
        os.environ.update(fx["env"])
        sock = os.path.join(self.tmp, "s.sock")
        if fx["socket"] == "session":
            os.environ["DUN_CTL"] = sock
        elif fx["socket"] == "dund":
            os.environ["DUN_MCP_SOCK"] = sock
        else:
            os.environ["DUN_HOME"] = os.path.join(self.tmp, "none")
            os.environ["XDG_RUNTIME_DIR"] = self.tmp
            with self.assertRaises(_runtime.NoSocket) as cm:
                dun_mcp.servers()
            self.assertEqual(_runtime.exit_code(cm.exception), fx["exit"])
            return None
        out = os.path.join(self.tmp, "out")
        want = json.loads(json.dumps(fx["request"]))
        params = want.get("params") or {}
        if params.get("out_dir"):
            params["out_dir"] = out
        if "workspace" in params:
            params["workspace"] = os.getcwd()

        def before(req):
            for f in fx.get("files") or []:
                p = os.path.join(out, os.path.relpath(f["path"], "/work/out"))
                os.makedirs(os.path.dirname(p), exist_ok=True)
                with open(p, "wb") as fh:
                    fh.write(base64.b64decode(f["data"]))

        srv = FakeServer(sock, fx["reply"], before)
        self.addCleanup(srv.close)
        try:
            outcome = drive(want["method"], params), None
        except _runtime.McpError as e:
            outcome = None, e
        self.assertEqual(len(srv.requests), 1)
        self.assertEqual(norm(srv.requests[0]), norm(want))
        self.assertIsInstance(srv.requests[0]["timeout_ms"], int)
        return outcome


class Fixtures(Base):
    pass


def make(path):
    fx = json.load(open(path))

    def t(self):
        got = self.replay(fx)
        if got is None:
            return
        res, err = got
        err_reply = (fx["reply"] or {}).get("error")
        if err_reply:
            self.assertIsNotNone(err, "expected %s" % err_reply["code"])
            self.assertEqual(err.code, err_reply["code"])
            self.assertEqual(err.data, err_reply.get("data"))
            self.assertEqual(err.message, err_reply["message"])
            self.assertEqual(_runtime.exit_code(err), fx["exit"])
            self.assertIs(type(err), _runtime._CODES[err.code])
        elif fx["exit"] == 1:  # is_error result
            self.assertIsInstance(err, dun_mcp.ToolError)
            self.assertTrue(err.result.is_error)
            self.assertEqual(err.result.content, fx["reply"]["result"]["content"])
        else:
            self.assertIsNone(err, err)
            r = fx["reply"]["result"]
            if fx["request"]["method"] == "mcp.call":
                self.assertEqual(res.content, r["content"])
                self.assertEqual(res.structured, r.get("structured"))
                self.assertEqual(res.files, r.get("files", []))
                self.assertEqual(res.stale, r.get("stale", False))
                self.assertEqual(res.hash, r["hash"])
            elif fx["request"]["method"] == "mcp.servers":
                self.assertEqual(res, r["servers"])
            elif fx["request"]["method"] == "mcp.tools":
                self.assertEqual(res, r["tools"])
            else:
                self.assertEqual(res, r)
        for f in fx.get("files") or []:
            if err is None and fx["request"]["method"] == "mcp.call":
                p = os.path.join(self.tmp, "out", os.path.relpath(f["path"], "/work/out"))
                self.assertTrue(os.path.exists(p))
        return None

    return t


for _p in sorted(glob.glob(os.path.join(CALLS, "[0-9]*.json"))):
    _n = os.path.basename(_p)[:-5].replace("-", "_")
    setattr(Fixtures, "test_" + _n, make(_p))


class Behavior(Base):
    def serve(self, reply, **env):
        sock = os.path.join(self.tmp, "b.sock")
        os.environ.update({"DUN_CTL": sock, "DUN_SESSION": "s1", "DUN_SESSION_TOKEN": "t"})
        srv = FakeServer(sock, reply)
        self.addCleanup(srv.close)
        return srv

    def test_newer_version(self):
        self.serve({"v": 2, "error": {"message": "shiny", "code": "bad_request"}})
        with self.assertRaises(dun_mcp.McpError) as cm:
            dun_mcp.servers()
        self.assertIn("v2", str(cm.exception))
        self.assertIn("shiny", str(cm.exception))

    def test_unknown_code_is_internal(self):
        self.serve({"v": 1, "error": {"message": "x", "code": "from_the_future"}})
        with self.assertRaises(dun_mcp.Internal):
            dun_mcp.servers()

    def test_ctl_does_not_fall_through(self):
        os.environ["DUN_CTL"] = os.path.join(self.tmp, "dead.sock")
        os.environ["DUN_MCP_SOCK"] = os.path.join(self.tmp, "x.sock")
        FakeServer(os.environ["DUN_MCP_SOCK"], {"v": 1, "result": {"servers": []}})
        with self.assertRaises(dun_mcp.NoSocket):
            dun_mcp.servers()

    def test_dund_socket_in_open_dir_gets_no_token(self):
        # A dir others may write (no sticky bit): another user could have
        # bound the socket, so the token is not sent.
        d = os.path.join(self.tmp, "open")
        os.mkdir(d)
        os.environ["DUN_MCP_SOCK"] = os.path.join(d, "mcp.sock")
        os.environ["DUN_MCP_TOKEN"] = "persontoken"
        srv = FakeServer(os.environ["DUN_MCP_SOCK"], {"v": 1, "result": {"servers": []}})
        os.chmod(d, 0o777)
        try:
            with self.assertRaises(dun_mcp.NoSocket):
                dun_mcp.servers()
            self.assertEqual(srv.requests, [])
            os.chmod(d, 0o1777)  # sticky (/tmp): taken
            dun_mcp.servers()
            self.assertEqual(len(srv.requests), 1)
        finally:
            os.chmod(d, 0o700)

    def test_stale_warns_once(self):
        res = {"v": 1, "result": {"content": [], "is_error": False, "stale": True, "hash": "h"}}
        self.serve(res)
        with warnings.catch_warnings(record=True) as w:
            warnings.simplefilter("always")
            dun_mcp.call("g", "t")
            dun_mcp.call("g", "t")
            dun_mcp.call("g", "u")
        self.assertEqual(len(w), 2)
        self.assertIn("g.t changed", str(w[0].message))

    def test_call_tool_structured_dict(self):
        self.serve({"v": 1, "result": {"content": [], "structured": {"a": 1},
                                       "is_error": False, "hash": "h"}})
        self.assertEqual(_runtime.call_tool("g", "t", {}, "h", typed=True), {"a": 1})

    def test_call_tool_untyped_ignores_structured(self):
        self.serve({"v": 1, "result": {"content": [], "structured": {"a": 1},
                                       "is_error": False, "hash": "h"}})
        r = _runtime.call_tool("g", "t", {}, "h", typed=False)
        self.assertIsInstance(r, _runtime.Result)
        self.assertEqual(r.structured, {"a": 1})

    def test_call_tool_typed_falls_back_to_result(self):
        self.serve({"v": 1, "result": {"content": [{"type": "text", "text": "hi"}],
                                       "is_error": False, "hash": "h"}})
        self.assertIsInstance(_runtime.call_tool("g", "t", {}, "h", typed=True), _runtime.Result)

    def test_call_tool_result(self):
        self.serve({"v": 1, "result": {"content": [{"type": "text", "text": "hi"}],
                                       "is_error": False, "hash": "h"}})
        r = _runtime.call_tool("g", "t", {}, "h")
        self.assertIsInstance(r, _runtime.Result)
        self.assertEqual(r.text, "hi")


class LazyServers(Base):
    def test_lazy_import_of_golden(self):
        import sys
        golden = os.path.join(GOLDEN, "raglit.golden.py")
        sock = os.path.join(self.tmp, "l.sock")
        os.environ.update({"DUN_CTL": sock, "DUN_SESSION": "s1", "DUN_SESSION_TOKEN": "t"})

        def reply(req):
            if req["method"] == "mcp.bindings":
                self.assertEqual(req["params"], {"server": "raglit", "lang": "python"})
                return {"v": 1, "result": {"server": "raglit", "lang": "python", "path": golden,
                                           "import": "dun_mcp.servers.raglit",
                                           "tools_hash": "x", "generator": "g"}}
            return {"v": 1, "result": {"content": [{"type": "text", "text": "ok"}],
                                       "is_error": False, "hash": "h"}}

        srv = FakeServer(sock, reply)
        self.addCleanup(srv.close)
        self.addCleanup(sys.modules.pop, "dun_mcp.servers.raglit", None)
        from dun_mcp.servers import raglit
        r = raglit.branch_list(index="main")
        self.assertEqual(r.text, "ok")
        call = [q for q in srv.requests if q["method"] == "mcp.call"][0]["params"]
        self.assertEqual(call["server"], "raglit")
        self.assertEqual(call["tool"], "branch_list")
        self.assertEqual(call["args"], {"index": "main"})
        self.assertEqual(len(call["hash"]), 64)
        self.assertIs(dun_mcp.servers.raglit, raglit)

    def test_lazy_import_of_dashed_id(self):
        # Server "a-b" is module a_b: the import asks for a_b, gets
        # unknown_server, and finds the id whose binding is that module.
        import sys
        mod = os.path.join(self.tmp, "a_b.py")
        with open(mod, "w") as f:
            f.write('SERVER = "a-b"\n')
        sock = os.path.join(self.tmp, "l.sock")
        os.environ.update({"DUN_CTL": sock, "DUN_SESSION": "s1", "DUN_SESSION_TOKEN": "t"})

        def reply(req):
            m, p = req["method"], req.get("params") or {}
            if m == "mcp.servers":
                return {"v": 1, "result": {"servers": [{"id": "a-b"}, {"id": "other"}]}}
            if m == "mcp.bindings" and p.get("server") == "a-b":
                return {"v": 1, "result": {"server": "a-b", "lang": "python", "path": mod,
                                           "import": "dun_mcp.servers.a_b", "tools_hash": "x", "generator": "g"}}
            return {"v": 1, "error": {"message": "no " + str(p.get("server")), "code": "unknown_server"}}

        srv = FakeServer(sock, reply)
        self.addCleanup(srv.close)
        self.addCleanup(sys.modules.pop, "dun_mcp.servers.a_b", None)
        from dun_mcp.servers import a_b
        self.assertEqual(a_b.SERVER, "a-b")
        asked = [q["params"]["server"] for q in srv.requests if q["method"] == "mcp.bindings"]
        self.assertEqual(asked, ["a_b", "a-b"])

    def test_unknown_server_is_import_error(self):
        sock = os.path.join(self.tmp, "l.sock")
        os.environ.update({"DUN_CTL": sock, "DUN_SESSION": "s1"})
        srv = FakeServer(sock, {"v": 1, "error": {"message": "no nope", "code": "unknown_server"}})
        self.addCleanup(srv.close)
        with self.assertRaises(ImportError):
            from dun_mcp.servers import nope  # noqa: F401

    def test_servers_module_is_callable(self):
        sock = os.path.join(self.tmp, "l.sock")
        os.environ.update({"DUN_CTL": sock})
        srv = FakeServer(sock, {"v": 1, "result": {"servers": [{"id": "a"}]}})
        self.addCleanup(srv.close)
        self.assertEqual(dun_mcp.servers(), [{"id": "a"}])


if __name__ == "__main__":
    unittest.main()
