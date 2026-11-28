"""mcpx runtime: one JSON line over a unix socket per call.

Protocol: docs/mcpx-protocol.md. Stdlib only, Python 3.9+.
"""
from __future__ import annotations

import json
import os
import socket
import sys
import warnings
from dataclasses import dataclass, field
from typing import Any, Dict, List, Optional, Set, Tuple

PROTOCOL_VERSION = 1
MAX_REPLY = 128 << 20

# default and maximum wait per method, seconds (spec "Timeouts")
_DEFAULT_TIMEOUT = {"mcp.servers": 10, "mcp.tools": 60, "mcp.bindings": 60, "mcp.call": 120}


class McpError(Exception):
    """A protocol error reply. `code` is the wire code; `data` its detail."""

    code = "internal"

    def __init__(self, message: str = "", code: Optional[str] = None, data: Any = None):
        super().__init__(message)
        self.message = message
        if code is not None:
            self.code = code
        self.data = data

    def __str__(self) -> str:
        return self.message


class BadRequest(McpError):
    code = "bad_request"


class NotAllowed(McpError):
    code = "not_allowed"


class UnknownServer(McpError):
    code = "unknown_server"


class UnknownTool(McpError):
    code = "unknown_tool"


class ToolOff(McpError):
    code = "tool_off"


class InvalidArgs(McpError):
    code = "invalid_args"


class Stale(McpError):
    code = "stale"


class NeedsLogin(McpError):
    code = "needs_login"


class Unavailable(McpError):
    code = "unavailable"


class Upstream(McpError):
    code = "upstream"


class Timeout(McpError):
    code = "timeout"


class TooLarge(McpError):
    code = "too_large"


class Internal(McpError):
    code = "internal"


class NoSocket(McpError):
    """No session socket and no dund mcp socket (exit 4; never on the wire)."""

    code = "no_socket"


class ToolError(McpError):
    """The tool ran and set isError. `.result` is the Result."""

    code = "is_error"

    def __init__(self, message: str, result: "Result"):
        super().__init__(message, data=None)
        self.result = result


_CODES = {c.code: c for c in (
    BadRequest, NotAllowed, UnknownServer, UnknownTool, ToolOff, InvalidArgs, Stale,
    NeedsLogin, Unavailable, Upstream, Timeout, TooLarge, Internal)}

# exit code per error code (protocol.ExitFor); 1 for any other
EXIT = {"bad_request": 2, "unknown_server": 2, "unknown_tool": 2, "invalid_args": 2,
        "stale": 2, "needs_login": 3, "no_socket": 4}


def exit_code(err: McpError) -> int:
    return EXIT.get(err.code, 1)


@dataclass
class Result:
    """A tool's result. `content` is MCP's block list, as sent."""

    content: List[Dict[str, Any]] = field(default_factory=list)
    structured: Any = None
    is_error: bool = False
    files: List[Dict[str, Any]] = field(default_factory=list)
    stale: bool = False
    hash: str = ""

    @property
    def text(self) -> str:
        """The text blocks, joined with newlines."""
        return "\n".join(b.get("text", "") for b in self.content
                         if isinstance(b, dict) and b.get("type") == "text")

    @classmethod
    def from_wire(cls, r: Dict[str, Any]) -> "Result":
        return cls(content=list(r.get("content") or []), structured=r.get("structured"),
                   is_error=bool(r.get("is_error")), files=list(r.get("files") or []),
                   stale=bool(r.get("stale")), hash=r.get("hash") or "")


def _find_socket() -> Tuple[str, str, Optional[str]]:
    """(path, token, session) by the spec's lookup order."""
    env = os.environ
    ctl = env.get("DUN_CTL")
    if ctl:
        # a set DUN_CTL never falls through to dund
        return ctl, env.get("DUN_SESSION_TOKEN", ""), env.get("DUN_SESSION") or None
    path = env.get("DUN_MCP_SOCK") or _dund_socket(env)
    if path and os.path.exists(path):
        why = _not_mine(path)
        if why:
            raise NoSocket("dund mcp socket " + path + ": " + why)
        return path, env.get("DUN_MCP_TOKEN", ""), None
    raise NoSocket("no socket: no DUN_CTL and no dund mcp socket")


def _not_mine(path: str) -> str:
    """Why the person's token must not go to path ('' when it may): the
    socket is another user's, or its directory is another user's or
    writable by every user without the sticky bit (another user could bind the
    path first)."""
    import stat
    st = os.lstat(path)
    if not stat.S_ISSOCK(st.st_mode):
        return "not a socket"
    if st.st_uid != os.getuid():
        return "owned by another user"
    d = os.stat(os.path.dirname(path) or ".")
    if d.st_uid not in (os.getuid(), 0):
        return "its directory is another user's"
    if d.st_mode & 0o002 and not d.st_mode & stat.S_ISVTX:
        return "its directory is writable by others"
    return ""


def _dund_socket(env: Any) -> str:
    import hashlib
    home = env.get("DUN_HOME") or os.path.join(os.path.expanduser("~"), ".dun")
    p = os.path.join(home, "mcp.sock")
    if len(p) <= 100:  # dundcli.maxSocketPath
        return p
    d = env.get("XDG_RUNTIME_DIR") or os.environ.get("TMPDIR") or "/tmp"
    return os.path.join(d, "mcp-" + hashlib.sha256(home.encode()).hexdigest()[:12] + ".sock")


_next_id = 0


def request(method: str, params: Optional[Dict[str, Any]] = None,
            timeout: Optional[float] = None) -> Any:
    """Send one request, return the reply's result or raise McpError."""
    global _next_id
    path, token, session = _find_socket()
    _next_id += 1
    req: Dict[str, Any] = {"id": _next_id, "method": method, "token": token}
    if session:
        req["session"] = session
    if params:
        req["params"] = params
    wait = timeout if timeout is not None else _DEFAULT_TIMEOUT.get(method, 60)
    req["timeout_ms"] = int(wait * 1000)
    line = json.dumps(req, separators=(",", ":")).encode() + b"\n"
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    try:
        # the server answers `timeout` at the deadline; leave it time to say so
        s.settimeout(wait + 10)
        try:
            s.connect(path)
        except OSError as e:
            raise NoSocket("no socket: %s: %s" % (path, e.strerror or e)) from None
        s.sendall(line)
        buf = bytearray()
        while b"\n" not in buf:
            chunk = s.recv(1 << 16)
            if not chunk:
                break
            buf += chunk
            if len(buf) > MAX_REPLY + 1024:
                raise TooLarge("reply over the limit")
    except socket.timeout:
        raise Timeout("no reply within %ss" % wait) from None
    finally:
        s.close()
    raw = bytes(buf).split(b"\n", 1)[0]
    if not raw:
        raise Internal("connection closed with no reply")
    try:
        rep = json.loads(raw)
    except ValueError as e:
        raise Internal("bad reply: %s" % e) from None
    err = rep.get("error")
    v = rep.get("v", 0)
    if isinstance(v, int) and v > PROTOCOL_VERSION:
        msg = (err or {}).get("message") or "protocol v%d reply" % v
        raise McpError("server speaks protocol v%d, this dun_mcp knows v%d: %s; upgrade dun_mcp"
                       % (v, PROTOCOL_VERSION, msg), code="internal")
    if err:
        cls = _CODES.get(err.get("code") or "", Internal)
        e = cls(err.get("message") or "", data=err.get("data"))
        if cls is Internal:
            e.code = "internal"
        raise e
    return rep.get("result")


_warned: Set[Tuple[str, str]] = set()


def _call(server: str, tool: str, args: Optional[Dict[str, Any]], tool_hash: Optional[str],
          out_dir: Optional[str] = None, inline_max: Optional[int] = None,
          timeout: Optional[float] = None) -> Result:
    p: Dict[str, Any] = {"server": server, "tool": tool}
    if args:
        p["args"] = args
    if tool_hash:
        p["hash"] = tool_hash
    if out_dir:
        p["out_dir"] = os.path.abspath(out_dir)
    if inline_max is not None:
        p["inline_max"] = inline_max
    if not os.environ.get("DUN_CTL"):
        p["workspace"] = os.getcwd()
    res = Result.from_wire(request("mcp.call", p, timeout))
    if res.stale and (server, tool) not in _warned:
        _warned.add((server, tool))
        warnings.warn("dun_mcp: %s.%s changed since this binding was made; regenerate"
                      % (server, tool), RuntimeWarning, stacklevel=4)
    if res.is_error:
        raise ToolError(res.text or "tool %s.%s failed" % (server, tool), res)
    return res


def call_tool(server: str, tool: str, args: Dict[str, Any], tool_hash: str,
              typed: bool = False) -> Any:
    """Call a tool for generated bindings. `typed` is true when the tool has an
    outputSchema: then the structuredContent dict is returned, or the Result when
    the server sent none. Untyped: always the Result. Raises McpError
    (ToolError for isError)."""
    res = _call(server, tool, args, tool_hash)
    if typed and isinstance(res.structured, dict):
        return res.structured
    return res
