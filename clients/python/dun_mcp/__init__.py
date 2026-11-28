"""dun_mcp: call the MCP servers of a dun session from Python.

    from dun_mcp.servers import github      # typed bindings, made on demand
    github.search_repos(query="dun")

    import dun_mcp
    dun_mcp.servers()                        # [{"id": ..., "state": ...}]
    dun_mcp.call("github", "search_repos", query="dun")
"""
from __future__ import annotations

from typing import Any, Dict, List, Optional

from dun_mcp import _runtime
from dun_mcp._runtime import (  # noqa: F401
    BadRequest, Internal, InvalidArgs, McpError, NeedsLogin, NoSocket, NotAllowed,
    Result, Stale, Timeout, ToolError, ToolOff, TooLarge, Unavailable, UnknownServer,
    UnknownTool, Upstream,
)

from dun_mcp import servers  # noqa: E402  (a callable module: servers() lists)

__all__ = ["call", "servers", "tools", "bindings", "McpError", "Result", "ToolError"]


def call(server: str, tool: str, *, out_dir: Optional[str] = None,
         inline_max: Optional[int] = None, timeout: Optional[float] = None,
         **kwargs: Any) -> Result:
    """Call a tool with no binding and no stale check; always a Result.

    out_dir, inline_max and timeout (seconds) are options, not arguments; a
    tool argument with one of those names goes through `call_args`."""
    return _runtime._call(server, tool, kwargs, None, out_dir, inline_max, timeout)


def call_args(server: str, tool: str, args: Dict[str, Any], *, out_dir: Optional[str] = None,
              inline_max: Optional[int] = None, timeout: Optional[float] = None) -> Result:
    """Like call, with the arguments as a dict."""
    return _runtime._call(server, tool, args, None, out_dir, inline_max, timeout)


def _ws() -> Dict[str, Any]:
    import os
    return {} if os.environ.get("DUN_CTL") else {"workspace": os.getcwd()}


def tools(server: str) -> List[Dict[str, Any]]:
    """The server's tools that are on: {name, description, input_schema, hash, ...}."""
    return _runtime.request("mcp.tools", dict(_ws(), server=server))["tools"]


def bindings(server: str) -> Dict[str, Any]:
    """The generated Python module for the server: {path, import, tools_hash, ...}."""
    return _runtime.request("mcp.bindings", dict(_ws(), server=server, lang="python"))
