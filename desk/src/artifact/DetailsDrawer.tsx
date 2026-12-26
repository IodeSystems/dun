// The phone's chat details (ChatDetails.tsx): a drawer from the right, over
// a scrim, from the title bar's far-right button. A tap on the scrim, ×,
// Esc or Back (Phone.tsx) closes it, and so does anything opened from it.
// No swipe in from the right edge: Android's Back gesture is there.

import { useEffect, useLayoutEffect, useRef } from "react";
import { Boundary } from "../debug/Boundary";
import { ChatDetails } from "./ChatDetails";

export function DetailsDrawer({ skey, onClose }: { skey: string; onClose: () => void }) {
  const panel = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => panel.current?.focus({ preventScroll: true }), []);
  useEffect(() => {
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      onClose();
    };
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [onClose]);
  return (
    <>
      <div className="pScrim" onClick={onClose} aria-hidden />
      <div ref={panel} className="pDetails" role="dialog" aria-modal="true" aria-label="This chat's details" tabIndex={-1}>
        <Boundary where="details">
          <ChatDetails skey={skey} phone onDone={onClose} onClose={onClose} />
        </Boundary>
      </div>
    </>
  );
}
