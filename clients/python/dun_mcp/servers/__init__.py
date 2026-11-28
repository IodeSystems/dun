"""dun_mcp.servers: `from dun_mcp.servers import github`.

A server module that is not already on the path is asked for with
mcp.bindings and loaded from the path returned."""
from __future__ import annotations

import importlib.util
import os
import re
import sys
from types import ModuleType
from typing import Any, Dict, List

_loaded: Dict[str, ModuleType] = {}
_VALID = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


def __getattr__(name: str) -> Any:
    if name.startswith("__") or not _VALID.match(name):
        raise AttributeError(name)
    if name in _loaded:
        return _loaded[name]
    import importlib
    try:  # a module already on the path (a pre-linked session dir) wins
        return importlib.import_module("dun_mcp.servers." + name)
    except ModuleNotFoundError as e:
        if e.name != "dun_mcp.servers." + name:
            raise
    full = "dun_mcp.servers." + name
    r = _bindings(name, full)
    path = r["path"]
    spec = importlib.util.spec_from_file_location(full, path)
    if spec is None or spec.loader is None:
        raise ImportError("dun_mcp.servers.%s: cannot load %s" % (name, path))
    mod = importlib.util.module_from_spec(spec)
    sys.modules[full] = mod
    try:
        spec.loader.exec_module(mod)
    except BaseException:
        sys.modules.pop(full, None)
        raise
    _loaded[name] = mod
    return mod


def _basic(server: str) -> str:
    """The module name of a server id, but for the reserved-name suffix:
    each byte not [A-Za-z0-9_] as '_', a leading digit prefixed '_'
    (internal/mcpx/gen/python ident)."""
    out = "".join(c if c.isascii() and (c.isalnum() or c == "_") else "_" for c in server) or "_"
    return "_" + out if out[0].isdigit() else out


def _bindings(name: str, full: str) -> Dict[str, Any]:
    """mcp.bindings for the server whose module is `name`: the id itself,
    else (an id with '-' or '.', a reserved name's '_') the one server whose
    binding's import is `full`."""
    from dun_mcp import _runtime
    from dun_mcp._runtime import McpError
    ws = {} if os.environ.get("DUN_CTL") else {"workspace": os.getcwd()}

    def ask(server: str) -> Dict[str, Any]:
        return _runtime.request("mcp.bindings", dict(ws, server=server, lang="python"))
    try:
        r = ask(name)
        if r.get("import", full) == full:
            return r
    except McpError as e:
        if getattr(e, "code", "") != "unknown_server":
            raise ImportError("%s: %s" % (full, e)) from e
        first: Exception = e
    else:
        first = ImportError("%s: server %s's module is %s" % (full, name, r.get("import")))
    try:
        ids = [s["id"] for s in _runtime.request("mcp.servers", ws)["servers"]]
    except McpError as e:
        raise ImportError("%s: %s" % (full, e)) from e
    found = []
    for sid in ids:
        if sid == name or _basic(sid) not in (name, name[:-1] if name.endswith("_") else None):
            continue
        try:
            r = ask(sid)
        except McpError:
            continue
        if r.get("import") == full:
            found.append(r)
    if len(found) == 1:
        return found[0]
    if found:
        raise ImportError("%s: servers %s all have this module name" % (full, ", ".join(f["server"] for f in found)))
    raise ImportError("%s: %s" % (full, first)) from first


class _Callable(ModuleType):
    def __call__(self) -> List[Dict[str, Any]]:
        """dun_mcp.servers(): every server the caller may use, in id order, on or off."""
        from dun_mcp import _runtime
        return _runtime.request("mcp.servers", (
            {} if os.environ.get("DUN_CTL") else {"workspace": os.getcwd()}))["servers"]


sys.modules[__name__].__class__ = _Callable
