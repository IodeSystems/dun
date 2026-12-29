// Approve: the one approval every system change takes (docs/relay.md
// "Every change is approved"; docs/dun-acp.md "Approving a change"). A
// change is drafted at a host of the system, checked, signed by this
// device and proposed (app.startChange), then approved with this device's
// passkey, where it has one, or the authenticator's code, and the host
// takes it into the log and gossips it on. The passkey is asked first: a
// look-alike page cannot use it (the browser binds it to this system's
// address), while a typed code works on any page. A passkey that is
// cancelled, fails or is refused turns the form to the code
// (docs/decisions.md "Passkey first, the code as the fallback").
//
// One component for all of them, so another window adds a kind of change
// with one element (the Share… dialog's offers: <Approve ask={() =>
// offerAsk(owner, offer)} action="Share" onDone={…} />, the ask drafted
// by the owner). Cancel on the left,
// the action on the right; nothing but the code's field and the buttons.

import { useEffect, useRef, useState, type ReactNode } from "react";
import * as app from "./app";
import type { ApprovalGate } from "./flows";
import type { Ask } from "./log";
import { passkeyWords, passkeysHere } from "./passkey";
import { SysError, type Approval, type Approved } from "./syscalls";

export interface Approved1 {
  approved: Approved;
  approval: Approval;
  /** The host that approved it (its mailbox). */
  at: string;
}

export interface ApproveProps {
  /** The change, or a function that makes it when the person approves (from fields the caller holds, or asked of a host: a share's offer; null: not ready). */
  ask: Ask | (() => Ask | null | Promise<Ask | null>);
  /** The primary button's words: "Revoke", "Rename", "Add the host". */
  action: string;
  /** What the change does, in the person's words, above the approval. */
  children?: ReactNode;
  /** A removal: the button says so. */
  danger?: boolean;
  /** A host not to approve it at while another is on (the host being removed). */
  avoid?: string;
  /** The one host to approve it at (its system name or mailbox): a trust run's approval is its own host's. */
  at?: string;
  /** Before anything is drafted (an invite-only relay's admission of a newcomer). */
  before?: () => Promise<void>;
  /** After the passkey or the code, before the approval is sent (a join's: the new device has not cancelled; flows.Pending.commit). */
  gate?: ApprovalGate;
  /** What the host answered, the approval used, and where. */
  onDone(r: Approved1): void | Promise<void>;
  onCancel?: () => void;
  cancelLabel?: string;
  /** Another way out, first on the left (the Share… dialog's Stop sharing); Cancel then sits by the action. */
  left?: ReactNode;
  /** The action cannot run yet (a field the caller holds is not filled in). */
  disabled?: boolean;
  /** Focus the code's field (or the action) when shown. */
  autoFocus?: boolean;
}

/** Whether this device approves with a passkey here: it has one in the system, and the browser can use it. */
export function usePasskeyHere(): boolean {
  const has = app.useHostless((s) => !!s.view?.members.find((m) => m.you)?.passkey);
  return has && passkeysHere();
}

/** An approval's failure in the person's words. */
export function approvalWords(e: unknown): string {
  if (e instanceof SysError) {
    if (e.status === 401) return /passkey|webauthn/i.test(e.message) ? "The host refused the passkey: " + e.message : "That code is not right, or it was used already: type the one the authenticator shows now.";
    if (e.status === 429) return "Too many wrong codes or passkeys at this host: wait a few minutes.";
    if (e.status === 410) return "The change waited too long: approve it again.";
    if (e.status === 422) return "The change would not take effect: " + e.message.replace(/^the change would not take effect:?\s*/i, "");
    return e.message;
  }
  const n = (e as { name?: string })?.name;
  if (n && /Error$/.test(n) && n !== "Error" && n !== "TypeError") return passkeyWords(e);
  return e instanceof Error ? e.message : String(e);
}

export function Approve({ ask, action, children, danger, avoid, at, before, gate, onDone, onCancel, cancelLabel = "Cancel", left, disabled, autoFocus = true }: ApproveProps) {
  const passkey = usePasskeyHere();
  const [useCode, setUseCode] = useState(false);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const handle = useRef<{ key: string; h: app.ChangeHandle } | null>(null);
  const codeField = useRef<HTMLInputElement>(null);
  const fellBack = useRef(false);
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  const withCode = !passkey || useCode;
  const digits = code.replace(/\s/g, "");
  useEffect(() => {
    if (withCode && !busy && fellBack.current) {
      fellBack.current = false;
      codeField.current?.focus();
    }
  }, [withCode, busy]);

  const go = async () => {
    setBusy(true);
    setErr(null);
    let byPasskey = false;
    try {
      const a = typeof ask === "function" ? await ask() : ask;
      if (!a) return;
      const key = JSON.stringify(a);
      if (handle.current?.key !== key) {
        if (before) await before();
        handle.current = { key, h: await app.startChange(a, avoid, at) };
      }
      const h = handle.current.h;
      if (h.done) {
        handle.current = null;
        if (h.done.status !== "applied") throw new Error(`The system has this change already: ${h.done.status}${h.done.reason ? ` (${h.done.reason})` : ""}.`);
        await onDone({ approved: { hash: "", summary: h.summary, method: "", fate: h.done }, approval: { totp: "" }, at: h.at });
        return;
      }
      byPasskey = !withCode;
      const r = await h.approve(withCode ? { totp: digits } : "passkey", gate);
      handle.current = null;
      await onDone({ ...r, at: h.at });
    } catch (e) {
      if (e instanceof SysError && (e.status === 410 || e.status === 409)) handle.current = null; // propose it again
      if (live.current) {
        setErr(approvalWords(e));
        setCode("");
        // The passkey was cancelled, failed in the browser, or the host
        // refused it: the code is the way on. A host that is off or a
        // change that will not take effect is no passkey's fault.
        if (byPasskey && (!(e instanceof SysError) || e.status === 401)) {
          fellBack.current = true;
          setUseCode(true);
        }
      }
    } finally {
      if (live.current) setBusy(false);
    }
  };

  return (
    <form
      className="approve"
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy && !disabled && (!withCode || digits.length === 6)) void go();
      }}
    >
      {children}
      {withCode && (
        <>
          <label className="sr" htmlFor="approveCode">
            The authenticator's code
          </label>
          <input ref={codeField} id="approveCode" className="mono approveCode" inputMode="numeric" autoComplete="one-time-code" placeholder="the authenticator's code" value={code} onChange={(e) => setCode(e.target.value)} maxLength={8} disabled={busy} autoFocus={autoFocus} />
        </>
      )}
      {err && (
        <p className="err" role="alert">
          {err}
        </p>
      )}
      <div className="sysButtons">
        {left}
        {onCancel && (
          <button type="button" onClick={onCancel} disabled={busy}>
            {cancelLabel}
          </button>
        )}
        {passkey && (
          <button
            type="button"
            className="linkish small"
            onClick={() => {
              setUseCode(!useCode);
              setErr(null);
            }}
            disabled={busy}
          >
            {useCode ? "Use the passkey" : "Use the code instead"}
          </button>
        )}
        <button type="submit" className={"primary" + (danger ? " danger" : "")} disabled={busy || disabled || (withCode && digits.length !== 6)} autoFocus={autoFocus && !withCode}>
          {busy ? "Approving…" : action}
        </button>
      </div>
    </form>
  );
}
