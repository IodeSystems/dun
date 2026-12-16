// A model for dun on a host (the fresh user's step 3; docs/dun-acp.md "A
// window per host"): one found on the machine (a local server answering
// on loopback), or a provider's URL and key, which stays on that machine
// (POST /setup-model writes dun's config there). The key is checked with
// the provider first (POST /host/model-check), so a refused key is said
// before it is saved. The form is component state only: the key never
// enters the store or localStorage, and is dropped on save, cancel or
// failure. A model another host shares comes first when there is one
// (Shares.tsx SharedModels: it runs on that host, with its key).

import { useEffect, useState } from "react";
import * as store from "../store";
import { checkModel, localModels, type LocalModel } from "./hostwin";
import { SharedModels } from "./Shares";

export function ModelSetup({ host, onDone, onCancel }: { host: string; onDone?: () => void; onCancel?: () => void }) {
  const [found, setFound] = useState<LocalModel[] | null>(null);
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
    setErr("");
  };
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr("");
    setBusy("Asking the provider…");
    try {
      const c = (await checkModel(host, url.trim(), key.trim())) ?? { ok: true };
      if (!c.ok) {
        setKey("");
        setErr(c.refused ? `${c.error}: check the key, and that it is this provider's.` : c.error || "the provider did not answer");
        return;
      }
      if (c.models?.length && !c.models.includes(model.trim())) {
        setErr(`The provider has no model ${model.trim()}: it lists ${c.models.slice(0, 5).join(", ")}${c.models.length > 5 ? "…" : ""}.`);
        return;
      }
      setBusy("Saving…");
      const problem = await store.setupModel(host, url.trim(), key.trim(), model.trim());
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
        <label className="sr" htmlFor={id("model")}>
          Model
        </label>
        <input id={id("model")} className="mono" value={model} onChange={(e) => setModel(e.target.value)} placeholder="model" required />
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
    </div>
  );
}
