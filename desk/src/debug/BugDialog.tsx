// Report a bug or ask for a feature (the debug panel, Ctrl K, the side
// bar's foot): what happened in the person's words, an optional name and
// contact, the redacted debug report (on by default) and a screenshot (off
// by default), sent to the server's tracker (reports.ts). Where the server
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

/** One frame of the screen the person picks (the browser asks), as a JPEG's base64; null if they decline. */
async function screenshot(): Promise<string | null> {
  const md = navigator.mediaDevices as MediaDevices | undefined;
  if (!md?.getDisplayMedia) return null;
  let stream: MediaStream | null = null;
  try {
    stream = await md.getDisplayMedia({ video: true, audio: false, preferCurrentTab: true } as DisplayMediaStreamOptions);
    const v = document.createElement("video");
    v.srcObject = stream;
    v.muted = true;
    await v.play();
    const scale = Math.min(1, 1600 / (v.videoWidth || 1600));
    const c = document.createElement("canvas");
    c.width = Math.round((v.videoWidth || 1280) * scale);
    c.height = Math.round((v.videoHeight || 800) * scale);
    c.getContext("2d")!.drawImage(v, 0, 0, c.width, c.height);
    return c.toDataURL("image/jpeg", 0.75).replace(/^data:image\/jpeg;base64,/, "");
  } catch {
    return null;
  } finally {
    stream?.getTracks().forEach((t) => t.stop());
  }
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

function BugForm({ report, prefill, close }: { report?: DebugReport; prefill?: Prefill; close: () => void }) {
  const [kind, setKind] = useState<Kind>(prefill?.kind ?? "bug");
  const [text, setText] = useState(prefill?.text ?? "");
  const [name, setName] = useState(displayName);
  const [contact, setContact] = useState("");
  const [attach, setAttach] = useState(!prefill);
  const [shot, setShot] = useState(false);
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
  const submit = async () => {
    setBusy(true);
    setErr("");
    try {
      setDisplayName(name.trim());
      const s = shot ? await screenshot() : null;
      const f = await fileReport({ kind, text: text.trim(), contact: contact.trim(), displayName: name.trim(), report: attach ? rep() : undefined, screenshot: s ?? undefined });
      setDone(f);
      prefill?.onFiled?.(f);
    } catch (e) {
      setErr(String((e as Error).message ?? e));
    } finally {
      setBusy(false);
    }
  };
  const off = inf !== null && !inf.available;
  const label = inf?.label || "the issue tracker";
  return (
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
            <label className="bugCheck" title={inf && !inf.screenshots ? "This tracker takes no screenshots" : "The browser asks which screen to share; one frame is sent"}>
              <input type="checkbox" checked={shot} disabled={!inf?.screenshots} onChange={(e) => setShot(e.target.checked)} /> Attach a screenshot
            </label>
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
  );
}
