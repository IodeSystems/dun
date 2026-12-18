// A saved provider's model, URL or key, edited from its host's window
// (the Providers row's Edit…; internal/acpgw/dunmodel.go serveEditModel):
// the edit lands in dun's config on that host and makes the provider
// dun's model there. Find lists the provider's models (POST /models: by
// the provider's name, so its saved URL and key are used on the host, or
// by a new URL with the key typed for it). The saved key is never shown —
// the desk never has it; a key typed here lives in component state only
// and is dropped on save, cancel or failure. A URL change needs the new
// URL's key in the same edit when a key is saved: the gateway says so,
// and that is said plainly here, the key asked for. A provider another
// host shares (peer) takes a model only: its URL and key are its owner's.
// One this host shares out is this host's to edit, and the hosts it
// reaches are named, since a new URL or key is theirs too (decisions.md
// "A shared provider's URL and key are never written from the desk").
// dund restarts an idle engine when config.json changes (docs/
// sessions-and-dund.md "Config edits"): the form says so once.

import { useState } from "react";
import { editModel, searchModels } from "./shares";

/** How many found models are listed; the rest are counted. */
const SHOWN = 12;

export function ModelEdit({
  host,
  provider,
  label,
  peer,
  keySet,
  shared,
  model: start,
  onDone,
  onCancel,
}: {
  host: string;
  /** The saved provider's name ("openrouter", "desktop:corrallm"). */
  provider: string;
  /** Its name as the row says it. */
  label: string;
  peer: boolean;
  keySet: boolean;
  /** The hosts this host shares it with: they use its URL and key too. */
  shared?: string[];
  /** Its model now, when dun's model is on it. */
  model?: string;
  onDone: () => void;
  onCancel: () => void;
}) {
  const [model, setModel] = useState(start ?? "");
  const [url, setUrl] = useState("");
  const [key, setKey] = useState("");
  const [needKey, setNeedKey] = useState(false);
  const [found, setFound] = useState<{ models: string[]; why?: string; query: string } | null>(null);
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const id = (f: string) => `me-${f}-${host}-${provider}`;
  const find = async () => {
    setErr("");
    setBusy("Finding…");
    const query = model.trim();
    try {
      const q = !peer && url.trim() ? { url: url.trim(), key: key.trim() || undefined } : { provider };
      setFound({ ...(await searchModels(host, q, query)), query });
    } catch (e) {
      setFound(null);
      setErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr("");
    setBusy("Saving…");
    try {
      await editModel(host, { provider, model: model.trim(), ...(!peer && url.trim() ? { url: url.trim() } : {}), ...(!peer && key.trim() ? { key: key.trim() } : {}) });
      setKey("");
      onDone();
    } catch (e) {
      const m = (e as Error).message;
      setKey("");
      setErr(m);
      if (/needs the key/.test(m)) setNeedKey(true);
    } finally {
      setBusy("");
    }
  };
  const extra = found ? found.models.length - SHOWN : 0;
  return (
    <div className="msBox">
      <form className="msForm" onSubmit={save} aria-label={`Edit ${label} on ${host}`}>
        <label className="sr" htmlFor={id("model")}>
          Model on {label}
        </label>
        <input id={id("model")} className="mono" value={model} onChange={(e) => setModel(e.target.value)} placeholder="model (or part of one, then Find)" required />
        <button type="button" className="linkish" disabled={!!busy} onClick={() => void find()} title={`The models ${label} lists${model.trim() ? `, matching ${model.trim()}` : ""}`}>
          Find
        </button>
        {!peer && (
          <>
            <label className="sr" htmlFor={id("url")}>
              New URL for {label}
            </label>
            <input id={id("url")} className="mono" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="new URL (blank keeps it)" />
            <label className="sr" htmlFor={id("key")}>
              {needKey ? "Key for the new URL" : "New key"} (stays on {host})
            </label>
            <input
              id={id("key")}
              className="mono"
              type="password"
              value={key}
              onChange={(e) => setKey(e.target.value)}
              placeholder={needKey ? "key for the new URL" : keySet ? "new key (blank keeps the saved one)" : "key (optional)"}
              required={needKey && !!url.trim()}
              autoComplete="off"
            />
          </>
        )}
        <span className="msButtons">
          <button
            type="button"
            onClick={() => {
              setKey("");
              onCancel();
            }}
          >
            Cancel
          </button>
          <button type="submit" className="primary" disabled={!!busy || !model.trim() || (needKey && !!url.trim() && !key.trim())}>
            {busy === "Saving…" ? busy : "Save"}
          </button>
        </span>
        {peer && <p className="hwNote">Its URL and key are its owner's: only the model is chosen here.</p>}
        {!peer && shared?.length ? (
          <p className="hwNote">
            Shared with {shared.join(", ")}: a new URL or key here is what {shared.length === 1 ? shared[0] : "they"} use{shared.length === 1 ? "s" : ""} too.
          </p>
        ) : null}
        <p className="hwNote">Saving makes it dun's model on {host}. dun's sessions there restart on the change: an idle one now, a busy one when its turn ends.</p>
        {err && (
          <p className="hostErr small" role="alert">
            {err}
          </p>
        )}
      </form>
      {found && (
        <ul className="msFound" aria-label={`Models on ${label}`}>
          {found.models.length === 0 && <li className="muted">{found.why ? `${label} listed none: ${found.why}` : found.query ? `No model on ${label} matches ${found.query}.` : `${label} lists no model.`}</li>}
          {found.models.slice(0, SHOWN).map((m) => (
            <li key={m}>
              <button
                type="button"
                className="linkish mono"
                aria-pressed={m === model.trim()}
                onClick={() => {
                  setModel(m);
                  setFound(null);
                }}
              >
                {m}
              </button>
            </li>
          ))}
          {extra > 0 && <li className="muted">and {extra} more: narrow the search</li>}
        </ul>
      )}
    </div>
  );
}
