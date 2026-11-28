# Cross-check harness (Python side): python3 -I -B harness.py <lib> <module> <jobs.json>
# Calls each job through the generated module; prints one JSON outcome per job.
import importlib, inspect, json, re, sys, warnings

lib, mod, jobs_path = sys.argv[1:4]
sys.path.insert(0, lib)
from dun_mcp import _runtime as rt

m = importlib.import_module("dun_mcp.servers." + mod)
out = []
for job in json.load(open(jobs_path)):
    tool, args = job["tool"], job["args"]
    safe = re.sub(r"\W", "_", tool)
    fn = getattr(m, tool, None) or getattr(m, safe, None) or getattr(m, safe + "_", None)
    if not callable(fn):
        out.append({"tool": tool, "skip": "no function"}); continue
    params = set(inspect.signature(fn).parameters)
    kw, ok = {}, True
    for k, v in args.items():
        n = k if k in params else re.sub(r"\W", "_", k)
        if n not in params:
            ok = False
        kw[n] = v
    if not ok:
        out.append({"tool": tool, "skip": "no param"}); continue
    rec = {"tool": tool}
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter("always")
        try:
            r = fn(**kw)
            if isinstance(r, rt.Result):
                rec.update(kind="result", text=r.text, content=r.content, structured=r.structured,
                           files=r.files, stale=r.stale)
            else:
                rec.update(kind="structured", structured=r)
        except rt.ToolError as e:
            rec.update(kind="error", code=e.code, exit=rt.exit_code(e), text=e.result.text,
                       content=e.result.content, files=e.result.files, stale=e.result.stale)
        except rt.McpError as e:
            rec.update(kind="error", code=e.code, exit=rt.exit_code(e))
        rec["warned"] = len([x for x in w if "changed since" in str(x.message)])
    out.append(rec)
print(json.dumps(out))
