// New subproject from a prompt (docs/dun-acp.md "Projects (as built)"):
// the prompt, the folder's name (from the prompt, editable, checked free on
// the host), the agent, and what the new session starts with: the project's
// startup instructions when it has some, else, in a git checkout, an offer
// of a worktree on branch goal/<name>. Create (on the right) makes the
// folder, starts the session with the instructions and the prompt, and
// opens it.

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { AgentChoice } from "../agents/Agents";
import { agentOn, defaultAgentOf, tilde } from "../hosts";
import * as store from "../store";
import { checkSlug, newSubproject, type ProjectNode, type SlugCheck } from "./api";
import { slugPreview, validSlug } from "./model";

export interface NewRequest {
  host: string;
  parent: ProjectNode;
  how?: "new" | "tab" | "right" | "down";
  /** Called with the new subproject's path once it is made. */
  onMade?: (path: string) => void;
}

let req: NewRequest | null = null;
const subs = new Set<() => void>();
const emit = () => subs.forEach((f) => f());

export function openNewSubproject(r: NewRequest) {
  req = r;
  store.set({ switcher: false, mode: null });
  emit();
}

export function closeNewSubproject() {
  req = null;
  emit();
}

/** Rendered once by the desk and the phone, outside the side bar. */
export function NewSubprojectDialog() {
  const r = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => req,
  );
  if (!r) return null;
  return <Dialog key={r.host + "\n" + r.parent.path} r={r} />;
}

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");

function Dialog({ r }: { r: NewRequest }) {
  const st = store.useStore((s) => s);
  const info = store.hostInfo(r.host, st);
  const [prompt, setPrompt] = useState("");
  const [slug, setSlug] = useState("");
  const [typed, setTyped] = useState(false); // the person edited the name: it no longer follows the prompt
  const [picked, setAgent] = useState(r.parent.agent && agentOn(info, r.parent.agent) ? r.parent.agent : "");
  const agent = (picked && agentOn(info, picked) ? picked : defaultAgentOf(info)?.name) ?? "";
  const [check, setCheck] = useState<SlugCheck | null>(null);
  const [worktree, setWorktree] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const text = useRef<HTMLTextAreaElement>(null);
  useEffect(() => text.current?.focus(), []);

  // The name: derived from the prompt until typed; the host says whether it is free.
  const [checkedFor, setCheckedFor] = useState<string | null>(null);
  const name = typed ? slug : check && checkedFor === prompt ? check.slug : slugPreview(prompt);
  useEffect(() => {
    let live = true;
    const t = setTimeout(() => {
      checkSlug(r.host, r.parent.path, prompt, typed ? slug : "").then(
        (c) => {
          if (!live) return;
          setCheck(c);
          setCheckedFor(typed ? null : prompt);
          setError("");
        },
        (e) => live && setError((e as Error).message),
      );
    }, 200);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [r.host, r.parent.path, prompt, slug, typed]);

  const nameOK = validSlug(name) && !(check && check.slug === name && !check.free);
  const nameNote = !validSlug(name) ? "Lower-case letters and digits, joined by single - _ or ." : check && check.slug === name && !check.free ? check.reason : "";
  const canCreate = prompt.trim() !== "" && nameOK && !!agent && !busy;
  const create = async () => {
    if (!canCreate) return;
    setBusy(true);
    setError("");
    try {
      const res = await newSubproject(r.host, { parent: r.parent.path, prompt, slug: name, agent, worktree: worktree && !check?.startup });
      closeNewSubproject();
      r.onMade?.(res.path);
      if (res.sessionId && res.agent) store.resumeSession(r.host, res.agent, res.sessionId, res.path, r.how ?? (st.phone ? "tab" : "new"));
      store.toast(res.warning ? `${res.title}: ${res.warning}` : `Made ${res.slug}${res.branch ? ` on ${res.branch}` : ""}: its session has the prompt`);
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  };
  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closeNewSubproject();
    } else if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      void create();
    }
  };
  const home = store.homeOf(r.host, st);
  return (
    <div className="scrim" onMouseDown={closeNewSubproject}>
      <div className="picker newSub" role="dialog" aria-label="New subproject" aria-modal="true" onKeyDown={onKey} onMouseDown={(e) => e.stopPropagation()}>
        <div className="pkHead">
          <div>
            <h2>New subproject</h2>
            <p className="muted small">
              in <strong>{r.parent.title}</strong> · <span className="mono">{tilde(r.parent.path, home)}</span>
              {st.hosts.length > 1 ? ` @ ${r.host}` : ""}
            </p>
          </div>
          <span className="grow" />
          <label className="pkAgent">
            <span className="sr">Agent</span>
            <AgentChoice h={info} value={agent} onChange={setAgent} />
          </label>
        </div>
        <div className="nsBody">
          <label className="nsLabel" htmlFor="nsPrompt">
            What is it for? <span className="muted">This is its session's first message.</span>
          </label>
          <textarea id="nsPrompt" ref={text} rows={6} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder="Fix the login redirect loop for SSO users…" />
          <div className="nsRow">
            <label className="nsLabel" htmlFor="nsName">
              Folder
            </label>
            <span className="mono muted nsParent">{tilde(r.parent.path, home)}/</span>
            <input
              id="nsName"
              className="mono"
              value={name}
              spellCheck={false}
              autoCapitalize="off"
              autoCorrect="off"
              aria-invalid={!nameOK}
              onChange={(e) => {
                setTyped(true);
                setSlug(e.target.value);
              }}
            />
            {typed && (
              <button type="button" className="projLink" onClick={() => (setTyped(false), setSlug(""))} title="Name it from the prompt again">
                From the prompt
              </button>
            )}
          </div>
          {nameNote && <p className="nsNote bad">{nameNote}</p>}
          {check?.startup ? (
            <details className="nsStartup">
              <summary>
                Startup instructions from <span className="mono">{tilde(check.startupFrom ?? "", home)}</span>
              </summary>
              <pre>{check.startup}</pre>
              <p className="muted small">They go first in the new session, then your prompt. They own git and anything else the project sets up.</p>
            </details>
          ) : (
            <>
              {check?.git && (
                <label className="nsCheck">
                  <input type="checkbox" checked={worktree} onChange={(e) => setWorktree(e.target.checked)} />
                  New git worktree on branch <span className="mono">goal/{name}</span>
                </label>
              )}
              <p className="muted small nsHint">
                No startup instructions here. A <span className="mono">## Subprojects</span> section in the project's AGENTS.md, with <span className="mono">### Startup</span> and <span className="mono">### Teardown</span>, says how its subprojects start and finish.
              </p>
            </>
          )}
          {error && <p className="nsNote bad">{error}</p>}
        </div>
        <div className="pkFoot">
          <span className="muted small pkHere">
            <kbd>{mac ? "⌘↵" : "Ctrl+↵"}</kbd> creates
          </span>
          <button type="button" onClick={closeNewSubproject}>
            Cancel
          </button>
          <button type="button" className="primary" disabled={!canCreate} onClick={() => void create()}>
            {busy ? "Creating…" : "Create"}
          </button>
        </div>
      </div>
    </div>
  );
}
