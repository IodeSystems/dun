// A plan's watches and living artifacts in its view (living.ts; docs/
// dun-acp.md "Watches and artifacts in the desk"). Each artifact is one
// line, its name and what keeps it; opened (or pinned), it renders —
// markdown, a mermaid diagram, an image, text — and is read again when
// its file changes. Its controls: Run now (the main one, on the right; in
// bold words, not filled or coloured: the page is the thing in focus, its controls
// the process, Carl 2026-12-20),
// Definition (its fields, its script, its triggers, its last run, its
// history, each past render to step back to), Edit script, Pause or
// Resume, Discuss (its owner's session), Pin. A raw one is edited in
// place. A step's watch is one quiet line under the step: last checked,
// last change, Check now. Plain signals. What opens (docs/decisions.md
// "What opens: the signal of the thing in focus"): an artifact the plan
// keeps for the person is the thing they asked for, open from the start;
// dun's own plan.mmd (derived) and the watches are steps, folded, a click
// away; the person's open or shut is kept for the view's life.

import { useEffect, useState } from "react";
import { DiagramBlock } from "../markdown/DiagramBlock";
import { Markdown } from "../markdown/Markdown";
import { openPlanSession } from "./PlansWin";
import type { Plan } from "./plans";
import {
  agoOf,
  artifactsOf,
  byWord,
  ConflictError,
  editScript,
  failed,
  fileURL,
  getRuns,
  getScript,
  isPinned,
  modeWord,
  pause,
  poke,
  readText,
  runURL,
  runWord,
  setPinned,
  stateWords,
  writeRaw,
  type LiveItem,
  type LiveRun,
  type LiveScript,
} from "./living";

type Again = () => void;

/** The plan's artifacts (and its own watches), under its steps. */
export function PlanArtifacts({ p, items, again }: { p: Plan; items: LiveItem[]; again: Again }) {
  const [, setPins] = useState(0);
  const pinned = (k: string) => isPinned(p.host, p.session, k);
  const list = artifactsOf(items, pinned);
  if (list.length === 0) return null;
  return (
    <>
      <h3 className="plSub plSubQuiet">Kept current</h3>
      <ul className="lvList" aria-label="Artifacts">
        {list.map((it) => (
          <ArtifactRow key={it.key} p={p} it={it} again={again} pinned={pinned(it.key)} onPin={() => setPins((n) => n + 1)} />
        ))}
      </ul>
    </>
  );
}

function itemName(it: LiveItem): string {
  if (it.kind === "watch") return "watch: " + (it.command ?? it.key);
  return it.file ?? it.key;
}

function ArtifactRow({ p, it, again, pinned, onPin }: { p: Plan; it: LiveItem; again: Again; pinned: boolean; onPin: () => void }) {
  const [open, setOpen] = useState(pinned || (it.kind === "artifact" && it.mode !== "derived"));
  const state = stateWords(it);
  return (
    <li className={"lvItem" + (it.last && failed(it.last) ? " bad" : "")}>
      <div className="lvLine">
        <button type="button" className="lvName" aria-expanded={open} onClick={() => setOpen(!open)} title={open ? "Close it" : "Open it"}>
          {itemName(it)}
        </button>
        <span className="lvMode">{modeWord(it)}</span>
        {state && <span className="lvState">{state}</span>}
        {pinned && <span className="lvMode">pinned</span>}
      </div>
      {open && <ItemOpen p={p} it={it} again={again} pinned={pinned} onPin={onPin} />}
    </li>
  );
}

/** An item opened: its content, then its controls; its definition or an editor in place of the controls' row when asked. */
function ItemOpen({ p, it, again, pinned, onPin }: { p: Plan; it: LiveItem; again: Again; pinned: boolean; onPin: () => void }) {
  const [view, setView] = useState<"" | "definition" | "script" | "edit">("");
  const [err, setErr] = useState("");
  const [past, setPast] = useState<LiveRun | null>(null);
  const act = (f: () => Promise<unknown>) => () => {
    setErr("");
    f().then(again, (e) => setErr(e instanceof Error ? e.message : String(e)));
  };
  const runs = it.mode !== "raw";
  return (
    <div className="lvOpen">
      {past ? <PastRender p={p} it={it} run={past} onBack={() => setPast(null)} /> : <Content p={p} it={it} />}
      {it.mode === "scripted" && (
        <p className="lvNote">{it.handEdited ? "Edited by hand since its last render: the next one overwrites it. Edit its script instead." : "Its script writes this file: edit the script, not the file."}</p>
      )}
      {view === "definition" && <Definition p={p} it={it} onPick={setPast} />}
      {view === "script" && <ScriptEditor p={p} it={it} onDone={() => (setView(""), again())} />}
      {view === "edit" && <RawEditor p={p} it={it} onDone={() => (setView(""), again())} />}
      {view !== "script" && view !== "edit" && (
        <div className="plActs lvActs">
          {err && <span className="plErr">{err}</span>}
          <button type="button" className="lvQuiet" onClick={() => setView(view === "definition" ? "" : "definition")}>
            {view === "definition" ? "Hide definition" : "Definition"}
          </button>
          {it.command && (
            <button type="button" className="lvQuiet" onClick={() => setView("script")}>
              Edit script
            </button>
          )}
          {(it.mode === "scripted" || it.mode === "watch") && (
            <button type="button" className="lvQuiet" onClick={act(() => pause(p.host, p.session, it.key, !it.paused))}>
              {it.paused ? "Resume" : "Pause"}
            </button>
          )}
          <button type="button" className="lvQuiet" onClick={() => openPlanSession(p.host, p)} title="Open its owner's session">
            Discuss
          </button>
          <button type="button" className="lvQuiet" onClick={() => (setPinned(p.host, p.session, it.key, !pinned), onPin())} title={pinned ? "Unpin it from this view" : "Pin it open in this view"}>
            {pinned ? "Unpin" : "Pin"}
          </button>
          {runs ? (
            <button type="button" className="lvQuiet lvMain" disabled={it.running} onClick={act(() => poke(p.host, p.session, it.key))}>
              {it.running ? "Running…" : it.kind === "watch" ? "Check now" : "Run now"}
            </button>
          ) : (
            <button type="button" className="lvQuiet lvMain" onClick={() => setView("edit")}>
              Edit
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** Text read from url (again when url changes); null while it comes. */
function useText(url: string | null): { text: string | null; error: string } {
  const [got, setGot] = useState<{ url: string; text: string | null; error: string }>({ url: "", text: null, error: "" });
  useEffect(() => {
    if (!url) return;
    let live = true;
    readText(url).then(
      (text) => live && setGot({ url, text, error: "" }),
      (e) => live && setGot({ url, text: null, error: e instanceof Error ? e.message : String(e) }),
    );
    return () => {
      live = false;
    };
  }, [url]);
  // the last text stays while a new version comes: no flash
  return { text: got.text, error: got.url === url ? got.error : "" };
}

/** An item's content now: the artifact's file at its version, a watch's last output. */
function Content({ p, it }: { p: Plan; it: LiveItem }) {
  if (it.kind === "watch") {
    return it.last ? <Rendered p={p} format="text" url={runURL(p.host, p.session, it.key, it.last.n)} /> : <p className="lvNote">Not run yet.</p>;
  }
  if (!it.version) return <p className="lvNote">{it.mode === "raw" ? "Empty: Edit to write it." : "Not rendered yet."}</p>;
  return <Rendered p={p} format={it.format ?? "text"} url={fileURL(p.host, p.session, it.key, it.version)} />;
}

function Rendered({ p, format, url }: { p: Plan; format: string; url: string }) {
  const { text, error } = useText(format === "image" ? null : url);
  if (format === "image") return <img className="lvImg" src={url} alt="" />;
  if (error) return <p className="lvNote bad">{error}</p>;
  if (text === null) return <p className="lvNote">…</p>;
  switch (format) {
    case "markdown":
      return (
        <div className="lvDoc">
          <Markdown text={text} cwd={p.cwd} host={p.host} />
        </div>
      );
    case "mermaid":
      return <DiagramBlock text={text} copy={null} />;
  }
  return <pre className="lvText">{text}</pre>;
}

/** A past entry of the history, rendered as the artifact was then. */
function PastRender({ p, it, run, onBack }: { p: Plan; it: LiveItem; run: LiveRun; onBack: () => void }) {
  const format = run.kind === "script" || it.kind === "watch" ? "text" : (it.format ?? "text");
  return (
    <div className="lvPast">
      <p className="lvNote">
        {entryLine(run)}{" "}
        <button type="button" className="plLink" onClick={onBack}>
          Back to now
        </button>
      </p>
      <Rendered p={p} format={format} url={runURL(p.host, p.session, it.key, run.n)} />
    </div>
  );
}

function entryLine(r: LiveRun): string {
  const w = [`#${r.n}`, agoOf(r.at), runWord(r)];
  if (r.kind === "run" && r.by === "you") w.push("you ran it");
  return w.filter(Boolean).join(" · ");
}

/** Its fields, its script, its triggers, its last run and its history. */
function Definition({ p, it, onPick }: { p: Plan; it: LiveItem; onPick: (r: LiveRun) => void }) {
  const [script, setScript] = useState<LiveScript | null>(null);
  const [runs, setRuns] = useState<LiveRun[] | null>(null);
  useEffect(() => {
    let live = true;
    if (it.command) getScript(p.host, p.session, it.key).then((s) => live && setScript(s), () => {});
    getRuns(p.host, p.session, it.key).then((r) => live && setRuns(r), () => live && setRuns([]));
    return () => {
      live = false;
    };
  }, [p.host, p.session, it.key, it.last?.n, it.version]); // eslint-disable-line react-hooks/exhaustive-deps
  const last = it.last;
  return (
    <div className="lvDef" aria-label="Definition">
      {it.fields.length > 0 && <pre className="lvFields">{it.fields.join("\n")}</pre>}
      {it.mode === "derived" && <p className="lvNote">dun draws it from the plan at each change: no script.</p>}
      {script?.file && (
        <>
          <p className="lvLabel">{script.file}</p>
          <pre className="lvText">{script.text}</pre>
        </>
      )}
      <p className="lvNote">
        {it.kind === "watch" ? `every ${it.every ?? "10m"}` : it.on ? "on " + it.on : "edited by you and its owner"}
        {it.step ? ` · step ${it.step}` : ""}
        {it.next && !it.paused ? ` · next ${new Date(it.next).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}` : ""}
        {it.onChange ? ` · on change: ${it.onChange}` : ""}
      </p>
      {last && (
        <p className="lvNote">
          last run {agoOf(last.at)} · {last.ms} ms · exit {last.exit ?? "–"}
          {last.error ? " · " + last.error : ""}
          {last.truncated ? " · output cut" : ""}
        </p>
      )}
      {last?.stderr && <pre className="lvText lvErr">{last.stderr}</pre>}
      {runs && runs.length > 0 && (
        <>
          <p className="lvLabel">History</p>
          <ol className="lvRuns" aria-label="History">
            {runs.map((r) => (
              <li key={r.n}>
                <button type="button" className={"plLink" + (failed(r) ? " bad" : "")} onClick={() => onPick(r)} title="Show it as it was">
                  {entryLine(r)}
                </button>
                {r.kind !== "run" && <span className="lvMode"> {byWord(r.by)}</span>}
              </li>
            ))}
          </ol>
        </>
      )}
    </div>
  );
}

function Editor({ initial, label, note, onSave, onCancel }: { initial: string; label: string; note?: string; onSave: (t: string) => Promise<void>; onCancel: () => void }) {
  const [text, setText] = useState(initial);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <div className="lvEdit">
      <label className="plNote">
        <span className="lvLabel">{label}</span>
        <textarea rows={Math.min(24, Math.max(4, text.split("\n").length + 1))} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} />
      </label>
      <div className="plActs">
        {(err || note) && <span className={err ? "plErr" : "lvNote"}>{err || note}</span>}
        <button type="button" className="lvQuiet" onClick={onCancel}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || text === initial}
          onClick={() => {
            setBusy(true);
            setErr("");
            onSave(text).catch((e) => (setErr(e instanceof ConflictError ? "It changed while you edited it: cancel and open it again." : e instanceof Error ? e.message : String(e)), setBusy(false)));
          }}
        >
          Save
        </button>
      </div>
    </div>
  );
}

function ScriptEditor({ p, it, onDone }: { p: Plan; it: LiveItem; onDone: () => void }) {
  const [s, setS] = useState<LiveScript | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    getScript(p.host, p.session, it.key).then(setS, (e) => setErr(e instanceof Error ? e.message : String(e)));
  }, [p.host, p.session, it.key]);
  if (err) return <p className="lvNote bad">{err}</p>;
  if (!s) return <p className="lvNote">…</p>;
  return (
    <Editor
      initial={s.text}
      label={s.file ? s.file : `${s.field}: (in the plan)`}
      note="Saved as yours; it runs again, and its owner is told."
      onCancel={onDone}
      onSave={async (t) => {
        await editScript(p.host, p.session, it.key, t);
        onDone();
      }}
    />
  );
}

function RawEditor({ p, it, onDone }: { p: Plan; it: LiveItem; onDone: () => void }) {
  const url = it.version ? fileURL(p.host, p.session, it.key, it.version) : null;
  const { text, error } = useText(url);
  if (error) return <p className="lvNote bad">{error}</p>;
  if (url && text === null) return <p className="lvNote">…</p>;
  return (
    <Editor
      initial={text ?? ""}
      label={it.file ?? it.key}
      note="Its owner is told of your edit."
      onCancel={onDone}
      onSave={async (t) => {
        await writeRaw(p.host, p.session, it.key, t, it.version);
        onDone();
      }}
    />
  );
}

/** A step's watch, under the step: last checked, last change, Check now. */
export function StepWatch({ p, it, again }: { p: Plan; it: LiveItem; again: Again }) {
  const [open, setOpen] = useState(false);
  const [err, setErr] = useState("");
  const state = stateWords(it);
  return (
    <li className="plWatch">
      <div className="lvLine">
        <button type="button" className="lvName" aria-expanded={open} onClick={() => setOpen(!open)} title={it.command}>
          watch
        </button>
        <span className="lvState">{state || "not checked yet"}</span>
        <span className="grow" />
        {err && <span className="plErr">{err}</span>}
        <button
          type="button"
          className="plLink"
          disabled={it.running}
          onClick={() => {
            setErr("");
            poke(p.host, p.session, it.key).then(again, (e) => setErr(e instanceof Error ? e.message : String(e)));
          }}
        >
          {it.running ? "checking…" : "Check now"}
        </button>
      </div>
      {open && <ItemOpen p={p} it={it} again={again} pinned={false} onPin={() => {}} />}
    </li>
  );
}
