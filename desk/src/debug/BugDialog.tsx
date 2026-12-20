// Report a bug or ask for a feature (the debug panel, Ctrl K, the side
// bar's foot): what happened in the person's words, an optional name and
// contact, the redacted debug report (on by default) and a screenshot (off
// by default: a part of the screen the person drags to pick, or the whole
// window; capture.ts), sent to the server's tracker (reports.ts). Where the server
// has none it says so and offers Copy report and Download. Cancel on the
// left, the primary action on the right.
//
// Prefilled (a harness review's friction report, plans/friction.ts): the
// kind and the words given, nothing attached unless the person ticks it;
// what they send, edits and all, is what goes, and onFiled hears of it.
// Cancel sends nothing.

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { displayName, fileReport, info, setDisplayName, type Filed, type Info, type Kind } from "./reports";
import { buildReport, reportJSON, type DebugReport } from "./report";
import { MIN_PICK, captureScreenshot, normalizeSelection, type Rect, type ShotMode } from "./capture";
import "./debug.css";

/** What the form opens with (a friction report's). */
export interface Prefill {
  kind: Kind;
  text: string;
  /** Told the ref once the report is filed. */
  onFiled?: (f: Filed) => void;
}

let open: { report?: DebugReport; prefill?: Prefill } | null = null;
const subs = new Set<() => void>();
const setOpen = (v: typeof open) => {
  open = v;
  for (const f of subs) f();
};

/** Opens the form; report is the one to attach (a pop-out's: the desk's), else this page's when it is sent. */
export function openBug(report?: DebugReport, prefill?: Prefill) {
  setOpen({ report, prefill });
}

function download(text: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  a.download = `dun-desk-report-${new Date().toISOString().replace(/[:.]/g, "-")}.json`;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
}

export function BugDialog() {
  const o = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => open,
  );
  if (!o) return null;
  return <BugForm report={o.report} prefill={o.prefill} close={() => setOpen(null)} />;
}

/** What a filed report's answer says. */
export function filedWords(f: Filed): string {
  return `Reported as ${f.issue}${f.status ? "; waiting for review" : ""}.`;
}

/**
 * The drag over the live page that picks a part: pointerdown starts, a
 * move shows the rectangle, pointerup hands it to onPick. A click (a
 * drag under MIN_PICK), pointercancel, Cancel or Escape hands nothing
 * over — onCancel — and files nothing.
 */
function CaptureOverlay({ onPick, onCancel }: { onPick: (r: Rect) => void; onCancel: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const start = useRef<{ x: number; y: number } | null>(null);
  const onPickRef = useRef(onPick);
  const onCancelRef = useRef(onCancel);
  onPickRef.current = onPick;
  onCancelRef.current = onCancel;
  const [dragging, setDragging] = useState(false);
  const [sel, setSel] = useState<Rect | null>(null);
  useEffect(() => {
    if (!dragging || !start.current) return;
    const local = (e: PointerEvent) => {
      const b = ref.current?.getBoundingClientRect();
      return { x: e.clientX - (b?.x ?? 0), y: e.clientY - (b?.y ?? 0) };
    };
    const move = (e: PointerEvent) => start.current && setSel(normalizeSelection(start.current, local(e)));
    const up = (e: PointerEvent) => {
      if (!start.current) return;
      const r = normalizeSelection(start.current, local(e));
      start.current = null;
      setSel(null);
      setDragging(false);
      if (r.width >= MIN_PICK && r.height >= MIN_PICK) onPickRef.current(r);
      else onCancelRef.current();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      start.current = null;
      setSel(null);
      setDragging(false);
      onCancelRef.current();
    };
    // A browser-interrupted gesture cancels like Escape/Cancel: it must
    // not hand the in-progress rect to onPick.
    const cancel = () => {
      if (!start.current) return;
      start.current = null;
      setSel(null);
      setDragging(false);
      onCancelRef.current();
    };
    addEventListener("pointermove", move);
    addEventListener("pointerup", up);
    addEventListener("pointercancel", cancel);
    addEventListener("keydown", key);
    return () => {
      removeEventListener("pointermove", move);
      removeEventListener("pointerup", up);
      removeEventListener("pointercancel", cancel);
      removeEventListener("keydown", key);
    };
  }, [dragging]);
  return (
    <div
      ref={ref}
      className="captureOverlay"
      role="dialog"
      aria-label="Pick the part of the screen to capture"
      onPointerDown={(e) => {
        if (e.button !== 0 || e.isPrimary === false) return;
        const b = ref.current?.getBoundingClientRect();
        start.current = { x: e.clientX - (b?.x ?? 0), y: e.clientY - (b?.y ?? 0) };
        setSel({ x: start.current.x, y: start.current.y, width: 0, height: 0 });
        setDragging(true);
      }}
    >
      <p className="captureHint">Drag to pick the part of the screen to attach</p>
      <button type="button" className="captureCancel" onPointerDown={(e) => e.stopPropagation()} onClick={onCancel}>
        Cancel
      </button>
      {sel && (
        <div className="captureSelection" aria-hidden="true" style={{ left: sel.x, top: sel.y, width: sel.width, height: sel.height }} />
      )}
    </div>
  );
}

function BugForm({ report, prefill, close }: { report?: DebugReport; prefill?: Prefill; close: () => void }) {
  const [kind, setKind] = useState<Kind>(prefill?.kind ?? "bug");
  const [text, setText] = useState(prefill?.text ?? "");
  const [name, setName] = useState(displayName);
  const [contact, setContact] = useState("");
  const [attach, setAttach] = useState(!prefill);
  const [shot, setShot] = useState(false);
  const [shotMode, setShotMode] = useState<ShotMode>("window");
  const [picking, setPicking] = useState(false); // a part-picked report is waiting on a drag
  const [inf, setInf] = useState<Info | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [done, setDone] = useState<Filed | null>(null);
  const [copied, setCopied] = useState(false);
  const ta = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    ta.current?.focus();
    void info(true).then(setInf, () => setInf({ available: false }));
  }, []);
  const rep = () => report ?? buildReport();
  const bundle = () => JSON.stringify({ kind, text: text.trim(), report: attach ? rep() : undefined }, null, 2);
  const copyReport = async () => {
    await navigator.clipboard.writeText(text.trim() ? bundle() : reportJSON(rep()));
    setCopied(true);
  };
  // Files once the screenshot (if any) is in hand: no screenshot when
  // unchecked, the whole window, or the part the drag picked.
  const file = async (s: string | null) => {
    setBusy(true);
    setErr("");
    try {
      setDisplayName(name.trim());
      const f = await fileReport({ kind, text: text.trim(), contact: contact.trim(), displayName: name.trim(), report: attach ? rep() : undefined, screenshot: s ?? undefined });
      setDone(f);
      prefill?.onFiled?.(f);
    } catch (e) {
      setErr(String((e as Error).message ?? e));
    } finally {
      setBusy(false);
    }
  };
  const submit = async () => {
    if (shot && shotMode === "part") {
      // Nothing files until the drag over the page picks the part.
      setErr("");
      setPicking(true);
      return;
    }
    void file(shot ? await captureScreenshot() : null);
  };
  const pickPart = async (r: Rect) => {
    setPicking(false);
    void file(await captureScreenshot(r));
  };
  const off = inf !== null && !inf.available;
  const label = inf?.label || "the issue tracker";
  return (
    <>
    <div className="scrim bugScrim" onMouseDown={close}>
      <form
        className="bugForm"
        role="dialog"
        aria-label="Report a bug"
        onMouseDown={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === "Escape") close();
          else if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !done) {
            // Cmd/Ctrl Enter sends, from the text or anywhere in the form.
            e.preventDefault();
            e.currentTarget.requestSubmit();
          }
        }}
        onSubmit={(e) => {
          e.preventDefault();
          if (!busy && text.trim() && !off && inf !== null) void submit();
        }}
      >
        <h2>{kind === "bug" ? "Report a bug" : "Ask for a feature"}</h2>
        {done ? (
          <>
            <p role="status">
              {done.url ? (
                <>
                  Reported as{" "}
                  <a href={done.url} target="_blank" rel="noreferrer">
                    {done.issue}
                  </a>
                  {done.status ? "; waiting for review." : "."}
                </>
              ) : (
                filedWords(done)
              )}{" "}
              Thank you.
            </p>
            <div className="dlgButtons">
              <span className="grow" />
              <button type="button" className="primary" onClick={close}>
                Done
              </button>
            </div>
          </>
        ) : (
          <>
            <div className="bugKinds" role="radiogroup" aria-label="What it is">
              {(["bug", "feature"] as const).map((k) => (
                <label key={k} className="bugCheck">
                  <input type="radio" name="bugKind" checked={kind === k} onChange={() => setKind(k)} /> {k === "bug" ? "Something is wrong" : "Something is missing"}
                </label>
              ))}
            </div>
            <label htmlFor="bugText">{kind === "bug" ? "What happened?" : "What would you like?"}</label>
            <textarea id="bugText" ref={ta} rows={prefill ? 12 : 5} value={text} onChange={(e) => setText(e.target.value)} placeholder={kind === "bug" ? "What you did, what you expected, what happened instead" : "What you want to do, and what is in the way"} />
            <div className="bugWho">
              <input aria-label="Your name (optional)" placeholder="Your name (optional)" value={name} onChange={(e) => setName(e.target.value)} />
              <input aria-label="How to reach you (optional)" placeholder="How to reach you (optional)" value={contact} onChange={(e) => setContact(e.target.value)} />
            </div>
            <label className="bugCheck">
              <input type="checkbox" checked={attach} onChange={(e) => setAttach(e.target.checked)} /> Attach the debug report <span className="muted small">(redacted: no messages, tokens, cookies or keys)</span>
            </label>
            <label className="bugCheck" title={inf && !inf.screenshots ? "This tracker takes no screenshots" : "The browser asks which screen to share; drag to pick a part, or take the whole window"}>
              <input type="checkbox" checked={shot} disabled={!inf?.screenshots} onChange={(e) => setShot(e.target.checked)} /> Attach a screenshot
            </label>
            {shot && (
              <div className="bugShotModes" role="radiogroup" aria-label="Screenshot area">
                <label className="bugCheck">
                  <input type="radio" name="shotMode" value="part" checked={shotMode === "part"} onChange={() => setShotMode("part")} /> Part of the screen
                </label>
                <label className="bugCheck">
                  <input type="radio" name="shotMode" value="window" checked={shotMode === "window"} onChange={() => setShotMode("window")} /> Whole window
                </label>
              </div>
            )}
            {off ? (
              <p className="small" role="status">
                Bug reports are not set up here. Copy or download the report and send it another way.
              </p>
            ) : (
              inf && (
                <p className="small muted">
                  Goes to {label}, with this device's id{inf.signed ? ", signed by this device" : ""}.
                </p>
              )
            )}
            {err && <p className="err small">{err}</p>}
            <div className="dlgButtons">
              <button type="button" onClick={close}>
                Cancel
              </button>
              <span className="grow" />
              {off ? (
                <>
                  <button type="button" onClick={() => download(bundle())}>
                    Download
                  </button>
                  <button type="button" className="primary" onClick={() => void copyReport()}>
                    {copied ? "Copied" : "Copy report"}
                  </button>
                </>
              ) : (
                <button type="submit" className="primary" disabled={busy || !text.trim() || inf === null} title={`${navigator.platform.startsWith("Mac") ? "⌘" : "Ctrl"} Enter`}>
                  {busy ? "Reporting…" : inf?.label ? `Report to ${inf.label}` : "Report"}
                </button>
              )}
            </div>
          </>
        )}
      </form>
    </div>
    {picking && (
      <CaptureOverlay
        onPick={(r) => void pickPart(r)}
        onCancel={() => setPicking(false)}
      />
    )}
    </>
  );
}
