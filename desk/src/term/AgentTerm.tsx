// A terminal an agent created (ACP terminal/create), in its tool call's
// card: the gateway streams its output live (/term/ws on the session's
// workspace host), shown as text with the card's folding. Read-only: the
// agent runs the command, the person watches it.

import { useEffect, useState } from "react";
import { hostPath, wsURL } from "../hosts";
import { exitLabel, plainText } from "./ansi";
import "./term.css";
import { gwSocket } from "../net";

const FOLD_LINES = 12; // as the card's other output

interface Exit {
  exitCode?: number | null;
  signal?: string | null;
}

interface View {
  command?: string;
  args?: string[];
  cwd?: string;
  raw: string;
  truncated: boolean;
  exit?: Exit;
  gone?: string;
}

/** shown: what the card already says (its title, its command): not said again. */
export function AgentTerm({ host, id, shown = [] }: { host: string; id: string; shown?: string[] }) {
  const [v, setV] = useState<View>({ raw: "", truncated: false });
  const [all, setAll] = useState(false);

  useEffect(() => {
    if (!id) return;
    let live = true;
    let ws: WebSocket | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let tries = 0;
    let ended = false;
    // Output comes in many small pieces: they are shown a frame at a time.
    let pending = "";
    let frame = 0;
    const flush = () => {
      frame = 0;
      const add = pending;
      pending = "";
      if (live && add) setV((x) => ({ ...x, raw: x.raw + add }));
    };
    const connect = () => {
      ws = gwSocket(wsURL(hostPath(host, "term/ws?id=" + encodeURIComponent(id))));
      let hello = false;
      ws.onmessage = (e) => {
        let m: any;
        try {
          m = JSON.parse(e.data);
        } catch {
          return;
        }
        const p = m.params ?? {};
        if (m.method === "hello") {
          hello = true;
          tries = 0;
          pending = "";
          setV({ command: p.command, args: p.args, cwd: p.cwd, raw: p.output ?? "", truncated: !!p.truncated, exit: p.exitStatus });
          if (p.exitStatus) {
            ended = true;
            ws?.close();
          }
        } else if (m.method === "output") {
          pending += p.data ?? "";
          if (!frame) frame = requestAnimationFrame(flush);
        } else if (m.method === "exit") {
          flush();
          ended = true;
          setV((x) => ({ ...x, exit: p }));
          ws?.close();
        }
      };
      ws.onclose = () => {
        if (!live || ended) return;
        if (!hello && ++tries >= 3) {
          setV((x) => ({ ...x, gone: "The terminal's output is no longer kept (the gateway restarted, or it was released long ago)." }));
          return;
        }
        retry = setTimeout(connect, Math.min(8000, 500 * 2 ** tries));
      };
    };
    connect();
    return () => {
      live = false;
      clearTimeout(retry);
      if (frame) cancelAnimationFrame(frame);
      ws?.close();
    };
  }, [host, id]);

  const text = plainText(v.raw).replace(/\n+$/, "");
  const ls = text ? text.split("\n") : [];
  // A command's newest lines say most about it: the fold keeps the end.
  const fold = !all && ls.length > FOLD_LINES + 2;
  const cmd = v.command ? [v.command, ...(v.args ?? [])].join(" ") : "";
  const failed = v.exit && (v.exit.signal || (v.exit.exitCode ?? 0) !== 0);
  return (
    <div className={"tterm" + (v.exit ? "" : " running")} aria-label={"Terminal: " + (cmd || id)}>
      <div className="ttermHead mono small">
        {cmd && !shown.includes(cmd) ? <span className="ttermCmd">$ {cmd}</span> : <span className="muted">terminal</span>}
        <span className="grow" />
        <span className={"ttermStat" + (failed ? " bad" : v.exit ? " ok" : "")}>{v.gone ? "gone" : v.exit ? exitLabel(v.exit) : "● live"}</span>
      </div>
      {v.gone ? (
        <div className="toolBody muted small">{v.gone}</div>
      ) : (
        (ls.length > 0 || v.truncated) && (
          <div className="toolBody mono">
            {fold && (
              <button type="button" className="tmore" onClick={() => setAll(true)}>
                Show all {ls.length} lines
              </button>
            )}
            {v.truncated && <span className="muted">{"(earlier output dropped)\n"}</span>}
            {fold ? ls.slice(-FOLD_LINES).join("\n") : text}
          </div>
        )
      )}
    </div>
  );
}
