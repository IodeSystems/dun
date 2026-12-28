// A session's conversation drawn inside another view as its discussion (an
// ask's full screen, artifact/ArtifactView.tsx: the session that asked):
// the desk's own session rendering (tiles/SessionTile.tsx) in its
// discussion mode, part of the view and not a window in it: no plan line,
// no composer's bar. bare: no composer (the phone's view has its own, one
// for both tabs). Before it is loaded: start, when the view offers it (it
// is loaded only then), or a word why not.

import * as store from "../store";
import { SessionTile } from "../tiles/SessionTile";

export function ChatPane({
  skey,
  waiting,
  bare,
  onStart,
  about,
  head,
}: {
  skey?: string;
  waiting?: string;
  bare?: boolean;
  onStart?: () => void;
  /** What it is about: its composer says "Ask about <about>…". */ about?: string;
  /** The top of its conversation, in the log's scroll (SessionTile head). */ head?: React.ReactNode;
}) {
  const held = store.useStore((s) => (skey ? !!s.sessions[skey] : false));
  return (
    <div className="chatPane" aria-label="Discussion">
      {skey && held ? (
        <SessionTile
          skey={skey}
          discussion
          bare={bare}
          about={about}
          head={head}
        />
      ) : onStart ? (
        <>
          {head}
          <p className="chatWait">
            <button
              type="button"
              className="docLink chatStart"
              onClick={onStart}
              title="Talk it over with the session that asked"
            >
              Discuss
            </button>
          </p>
        </>
      ) : (
        <>
          {head /* the item it is about, shown before its chat is */}
          <p className="chatWait muted">{waiting ?? "Opening the session…"}</p>
        </>
      )}
    </div>
  );
}
