// The quiet link back to the window of whoever made something: a tool
// window's call or job (its session, or its sub-agent's, "child N"), and
// a sub-agent's own session window (its parent session).

import { sessionKey, sessionName } from "../hosts";
import * as store from "../store";
import "./toolwin.css";

export function MakerLink({ win, owner }: { win: { host: string; agent: string; sessionId: string; cwd: string }; owner?: string }) {
  const s = store.useStore((x) => x.sessions[sessionKey(win.host, win.agent, win.sessionId)]);
  const n = owner ? /^child (\d+)$/.exec(owner) : null;
  const name = n ? `sub-agent ${n[1]}` : sessionName(s ?? { cwd: win.cwd });
  return (
    <button type="button" className="twMaker" title={`Open ${name}, which made this`} onClick={() => store.openMaker(win, owner)}>
      {name}
    </button>
  );
}
