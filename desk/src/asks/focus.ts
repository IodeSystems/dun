// The composer focused as an ask, a new ask or a discussion opens (Carl
// 2026-12-22: opening any of them "never leaves you without a composer"):
// the person is where they type.

import { useEffect } from "react";

/** Focuses the composer (textarea#p-…) inside el once it is drawn, for each new key. */
export function useComposerFocus(el: React.RefObject<HTMLElement | null>, key: string) {
  useEffect(() => {
    const root = el.current;
    if (!root || !key) return;
    const focus = () => {
      const t = root.querySelector<HTMLTextAreaElement>("textarea[id^='p-']");
      if (!t || t.disabled) return false;
      t.focus();
      return true;
    };
    if (focus()) return;
    const mo = new MutationObserver(() => focus() && mo.disconnect());
    mo.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ["disabled"] });
    return () => mo.disconnect();
  }, [key]);
}

