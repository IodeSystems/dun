// The toast at the bottom of the desk, the phone and a pop-out
// (store.toast): a line, and a button when it has one (Undo, after
// removing sessions from the list).

import * as store from "./store";

export function Toast() {
  const text = store.useStore((s) => s.toast);
  const action = store.useStore((s) => s.toastAction);
  if (!text) return null;
  return (
    <div className={"toast" + (action ? " withAction" : "")} role="status">
      <span>{text}</span>
      {action && (
        <button className="toastAct" onClick={store.runToastAction}>
          {action.label}
        </button>
      )}
    </div>
  );
}
