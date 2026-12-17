// A session's conversation and composer, drawn inside another view (an
// ask's full screen, artifact/ArtifactView.tsx): the desk's own session
// rendering (tiles/SessionTile.tsx), bound to a session key. It knows
// nothing of what the conversation is about.

import * as store from "../store";
import { SessionTile } from "../tiles/SessionTile";

export function ChatPane({ skey, waiting }: { skey?: string; waiting?: string }) {
  const held = store.useStore((s) => (skey ? !!s.sessions[skey] : false));
  return (
    <div className="chatPane" aria-label="Discussion">
      {skey && held ? <SessionTile skey={skey} /> : <p className="chatWait muted">{waiting ?? "Opening the discussion…"}</p>}
    </div>
  );
}
