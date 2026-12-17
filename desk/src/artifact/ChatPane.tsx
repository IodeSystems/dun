// A session's conversation drawn inside another view as its discussion (an
// ask's full screen, artifact/ArtifactView.tsx): the desk's own session
// rendering (tiles/SessionTile.tsx) in its discussion mode, part of the
// view and not a window in it: no plan line, no composer's bar, the
// conversation it was forked from folded. bare: no composer (the phone's
// view has its own, one for both tabs). Before there is a session: start,
// when the view offers it (the fork is made only then), or a word why not.

import * as store from "../store";
import { SessionTile } from "../tiles/SessionTile";

export function ChatPane({ skey, waiting, bare, onStart }: { skey?: string; waiting?: string; bare?: boolean; onStart?: () => void }) {
  const held = store.useStore((s) => (skey ? !!s.sessions[skey] : false));
  return (
    <div className="chatPane" aria-label="Discussion">
      {skey && held ? (
        <SessionTile skey={skey} discussion bare={bare} />
      ) : onStart ? (
        <p className="chatWait">
          <button type="button" className="docLink chatStart" onClick={onStart} title="Talk it over with a copy of its owner, forked at the ask">
            Discuss
          </button>
        </p>
      ) : (
        <p className="chatWait muted">{waiting ?? "Opening the discussion…"}</p>
      )}
    </div>
  );
}
