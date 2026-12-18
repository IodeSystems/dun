// A box the person writes a message in outside a session's composer (an
// ask's answer, its reason to reject, the phone's ask composer), with the
// composer's keys (tiles/composerkeys.ts): Enter sends on the desktop,
// Shift/Alt+Enter a new line, Up walks the sent messages. What it sends is
// remembered in the composer's history.

import { useRef, type TextareaHTMLAttributes } from "react";
import * as store from "../store";
import { composerKeys } from "../tiles/composerkeys";
import * as history from "../tiles/history";

type Props = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "onChange"> & {
  value: string;
  onChange: (v: string) => void;
  /** Enter's send; nothing with no words. */
  onSend: (v: string) => void;
};

export function MessageBox({ value, onChange, onSend, ...rest }: Props) {
  const phone = store.useStore((s) => s.phone);
  const walk = useRef<history.Walk | null>(null);
  const send = () => {
    if (!value.trim()) return;
    history.remember(value);
    walk.current = null;
    onSend(value);
  };
  return (
    <textarea
      {...rest}
      value={value}
      onChange={(e) => {
        walk.current = null;
        onChange(e.target.value);
      }}
      onKeyDown={(e) => composerKeys(e, { text: value, set: (v) => onChange(v), phone, send, walk })}
    />
  );
}
