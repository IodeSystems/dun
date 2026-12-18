// A model for dun on a host (the fresh user's step 3; docs/dun-acp.md "A
// window per host"): one found on the machine (a local server answering
// on loopback), or a provider's URL and key, which stays on that machine
// (POST /setup-model writes dun's config there). Search lists the
// provider's models matching what the model field holds (POST /models,
// internal/acpgw/modelsearch.go); picking one fills the model and
// completes the setup through the same save — no terminal on the host.
// The key is checked with the provider first (POST /host/model-check),
// so a refused key is said before it is saved. The form is component
// state only: the key never enters the store or localStorage, and is
// dropped on save, cancel or failure. A model another host shares comes first when there is one
// (Shares.tsx SharedModels: it runs on that host, with its key).

import { useEffect, useState } from "react";
import * as store from "../store";
import { checkModel, localModels, type LocalModel } from "./hostwin";
import { SharedModels } from "./Shares";
import { searchModels } from "./shares";
import "./hostwin.css";

/** How many searched models are listed; the rest are counted. */
const SHOWN = 12;

export function ModelSetup({ host, onDone, onCancel }: { host: string; onDone?: () => void; onCancel?: () => void }) {
  const [found, setFound] = useState<LocalModel[] | null>(null);
  const [searched, setSearched] = useState<{ models: string[]; why?: string; query: string } | null>(null);
  const [url, setUrl] = useState("");
  const [key, setKey] = useState("");
  const [model, setModel] = useState("");
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    localModels(host)
      .then((l) => live && setFound(l))
      .catch(() => live && setFound([]));
    return () => {
      live = false;
    };
  }, [host]);
  const clear = () => {
    setUrl("");
    setKey("");
    setModel("");
    setSearched(null);
    setErr("");
  };
  const search = async () => {
    setErr("");
    setBusy("Searching…");
    const query = model.trim();
    try {
      setSearched({ ...(await searchModels(host, { url: url.trim(), key: key.trim() || undefined }, query)), query });
    } catch (e) {
      setSearched(null);
      setErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };
  const submit = async (m: string) => {
    setErr("");
    setBusy("Asking the provider…");
    try {
      const c = (await checkModel(host, url.trim(), key.trim())) ?? { ok: true };
      if (!c.ok) {
        setKey("");
        setErr(c.refused ? `${c.error}: check the key, and that it is this provider's.` : c.error || "the provider did not answer");
        return;
      }
      if (c.models?.length && !c.models.includes(m)) {
        setErr(`The provider has no model ${m}: it lists ${c.models.slice(0, 5).join(", ")}${c.models.length > 5 ? "…" : ""}.`);
        return;
      }
      setBusy("Saving…");
      const problem = await store.setupModel(host, url.trim(), key.trim(), m);
      if (problem) {
        setKey("");
        setErr(problem);
        return;
      }
      clear();
      onDone?.();
    } catch (e) {
      setKey("");
      setErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    await submit(model.trim());
  };
  const pick = async (m: string) => {
    setModel(m);
    setSearched(null);
    await submit(m);
  };
  const id = (f: string) => `ms-${f}-${host}`;
  return (
    <div className="msBox">
      <SharedModels host={host} onDone={onDone} />
      {found && found.length > 0 && (
        <ul className="msFound" aria-label={`Model servers on ${host}`}>
          {found.map((f) => (
            <li key={f.url}>
              <span>
                {f.name} <span className="muted">· {f.models.slice(0, 3).join(", ")}</span>
              </span>
              <button
                className="linkish"
                onClick={() => {
                  setUrl(f.url);
                  setModel(f.models[0] ?? "");
                  setKey("");
                }}
                title={`Use ${f.url} on ${host}`}
              >
                Use it
              </button>
            </li>
          ))}
        </ul>
      )}
      <form className="msForm" onSubmit={save}>
        <label className="sr" htmlFor={id("url")}>
          Provider URL on {host}
        </label>
        <input id={id("url")} className="mono" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://provider/v1" required />
        <label className="sr" htmlFor={id("key")}>
          Key (stays on {host})
        </label>
        <input id={id("key")} className="mono" type="password" value={key} onChange={(e) => setKey(e.target.value)} placeholder="key (stays on this host)" autoComplete="off" />
        <button
          type="button"
          className="linkish"
          disabled={!!busy || !url.trim()}
          onClick={() => void search()}
          title={model.trim() ? `The provider's models matching ${model.trim()}` : "Every model the provider lists"}
        >
          Search
        </button>
        <label className="sr" htmlFor={id("model")}>
          Model
        </label>
        <input id={id("model")} className="mono" value={model} onChange={(e) => setModel(e.target.value)} placeholder="model (or part of one, then Search)" required />
        <span className="msButtons">
          {onCancel && (
            <button
              type="button"
              onClick={() => {
                clear();
                onCancel();
              }}
            >
              Cancel
            </button>
          )}
          <button type="submit" className="primary" disabled={!!busy || !url.trim() || !model.trim()}>
            {busy || "Save"}
          </button>
        </span>
        {err && (
          <p className="hostErr small" role="alert">
            {err}
          </p>
        )}
      </form>
      {searched && (
        <ul className="msFound" aria-label={`Models on ${host}`}>
          {searched.models.length === 0 && (
            <li className="muted">
              {searched.why ? `${host} listed none: ${searched.why}` : searched.query ? `No model on ${host} matches ${searched.query}.` : `${host} lists no model.`}
            </li>
          )}
          {searched.models.slice(0, SHOWN).map((m) => (
            <li key={m}>
              <button type="button" className="linkish mono" aria-pressed={m === model.trim()} onClick={() => void pick(m)} title={`Use ${m} to complete the setup on ${host}`}>
                {m}
              </button>
            </li>
          ))}
          {searched.models.length > SHOWN && <li className="muted">and {searched.models.length - SHOWN} more: narrow the search</li>}
        </ul>
      )}
    </div>
  );
}
