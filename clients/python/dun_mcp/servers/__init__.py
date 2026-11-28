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
    from dun_mcp import _runtime
    from dun_mcp._runtime import McpError
    try:
        r = _runtime.request("mcp.bindings", dict(
            ({} if os.environ.get("DUN_CTL") else {"workspace": os.getcwd()}),
            server=name, lang="python"))
    except McpError as e:
        raise ImportError("dun_mcp.servers.%s: %s" % (name, e)) from e
    path = r["path"]
    full = "dun_mcp.servers." + name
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


class _Callable(ModuleType):
    def __call__(self) -> List[Dict[str, Any]]:
        """dun_mcp.servers(): every server the caller may use, in id order, on or off."""
        from dun_mcp import _runtime
        return _runtime.request("mcp.servers", (
            {} if os.environ.get("DUN_CTL") else {"workspace": os.getcwd()}))["servers"]


sys.modules[__name__].__class__ = _Callable
