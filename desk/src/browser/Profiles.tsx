// Opening a browser window: throwaway (nothing kept) or in one of the
// host's browser profiles, which keep their logins; and a small manager
// for the profiles (rename, delete, the agents allowed in each). Shown in
// a browser window that has no page yet (BrowserTile), so every way of
// opening a browser, on a desk or a phone, offers the same choice.

import { ChoiceList } from "../forms/ChoiceList";
import { useEffect, useState } from "react";
import * as store from "../store";
import { agentChoices, createProfile, deleteProfile, listProfiles, patchProfile, profileNameError, type ProfileInfo, type ProfilesAnswer } from "./profiles";

export interface OpenSpec {
  profile?: string;
  engine?: string;
}

export function BrowserChooser({ host, onPick }: { host: string; onPick: (spec: OpenSpec) => void }) {
  const [list, setList] = useState<ProfilesAnswer | null>(null);
  const [err, setErr] = useState("");
  const [naming, setNaming] = useState<string | null>(null);
  const [managing, setManaging] = useState(false);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setList(await listProfiles(host));
      setErr("");
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  useEffect(() => {
    void load();
  }, [host]);

  const chrome = list?.engines.find((e) => e.name === "chrome")?.found;
  const create = async () => {
    if (naming === null) return;
    const bad = profileNameError(naming);
    if (bad) return setErr(bad);
    setBusy(true);
    try {
      const p = await createProfile(host, naming);
      setNaming(null);
      onPick({ profile: p.name });
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="bChoose" role="dialog" aria-label={`Open a browser on ${host}`}>
      <h3>Open a browser on {host}</h3>
      <button className="bChoice primary" autoFocus onClick={() => onPick({})}>
        <strong>Throwaway window</strong>
        <span>Nothing is kept: its cookies go when it closes.{list ? ` (${list.throwaway})` : ""}</span>
      </button>
      {chrome && list?.throwaway !== "chrome" && (
        <button className="bChoice" onClick={() => onPick({ engine: "chrome" })}>
          <strong>Throwaway window in Chrome</strong>
          <span>Full Chrome instead of the light headless shell; still nothing kept.</span>
        </button>
      )}
      <div className="bChooseHead">
        <span>Profiles</span>
        <span className="muted small">keep their logins on {host}</span>
        <span className="grow" />
        {list && list.profiles.length > 0 && (
          <button className="tbtn" onClick={() => setManaging((m) => !m)} aria-expanded={managing}>
            {managing ? "Done" : "Manage…"}
          </button>
        )}
      </div>
      {list && !list.profilesOK && <div className="muted small">This host's gateway keeps no profiles.</div>}
      {list && list.profilesOK && !managing && (
        <div className="bProfiles">
          {list.profiles.map((p) => (
            <button key={p.name} className="bChoice" onClick={() => onPick({ profile: p.name })}>
              <strong>{p.name}</strong>
              <span>
                {p.engine || list.profileDefault}
                {p.agents.length ? ` · agents: ${p.agents.join(", ")}` : " · agents ask first"}
                {p.windows ? ` · ${p.windows} open` : ""}
              </span>
            </button>
          ))}
          {naming === null ? (
            <button className="bChoice bNew" onClick={() => setNaming("")}>
              <strong>New profile…</strong>
              <span>A browser that remembers its logins, in {list.profileDefault}.</span>
            </button>
          ) : (
            <form
              className="bNewForm"
              onSubmit={(e) => {
                e.preventDefault();
                void create();
              }}
            >
              <input aria-label="The new profile's name" placeholder="Name, e.g. work" autoFocus value={naming} onChange={(e) => setNaming(e.target.value)} />
              <button type="button" onClick={() => setNaming(null)}>
                Cancel
              </button>
              <button type="submit" className="primary" disabled={busy}>
                Create and open
              </button>
            </form>
          )}
        </div>
      )}
      {list && managing && <ProfileManager host={host} profiles={list.profiles} reload={load} />}
      {err && (
        <div className="bChooseErr" role="alert">
          {err}
        </div>
      )}
      <p className="muted small bPrivacy">
        A profile is kept on {host}'s disk under the gateway's home and is private to you: it holds live logins. With no OS keyring there, its cookies are stored readable by
        anyone who can read that directory.
      </p>
    </div>
  );
}

function ProfileManager({ host, profiles, reload }: { host: string; profiles: ProfileInfo[]; reload: () => Promise<void> }) {
  const hostInfo = store.useStore((s) => s.hosts.find((h) => h.name === host)); // (a new array each time would render forever)
  const hostAgents = hostInfo?.agents.map((a) => a.name) ?? [];
  const [renaming, setRenaming] = useState<{ from: string; to: string } | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [err, setErr] = useState("");
  const act = async (f: () => Promise<unknown>) => {
    try {
      await f();
      setErr("");
      await reload();
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  return (
    <div className="bManage" aria-label="Manage profiles">
      {profiles.map((p) => (
        <div key={p.name} className="bManRow">
          <div className="bManHead">
            {renaming?.from === p.name ? (
              <form
                className="bNewForm"
                onSubmit={(e) => {
                  e.preventDefault();
                  const bad = profileNameError(renaming.to);
                  if (bad) return setErr(bad);
                  void act(() => patchProfile(host, p.name, { name: renaming.to.trim() })).then(() => setRenaming(null));
                }}
              >
                <input aria-label={`New name for ${p.name}`} autoFocus value={renaming.to} onChange={(e) => setRenaming({ from: p.name, to: e.target.value })} />
                <button type="button" onClick={() => setRenaming(null)}>
                  Cancel
                </button>
                <button type="submit" className="primary">
                  Rename
                </button>
              </form>
            ) : (
              <>
                <strong>{p.name}</strong>
                <span className="muted small">
                  {p.engine || "default engine"}
                  {p.windows ? ` · ${p.windows} open` : ""}
                </span>
                <span className="grow" />
                <button className="tbtn" disabled={p.open} title={p.open ? "Close its windows to rename it" : undefined} onClick={() => setRenaming({ from: p.name, to: p.name })}>
                  Rename
                </button>
                <button className="tbtn" onClick={() => setDeleting(p.name)}>
                  Delete…
                </button>
              </>
            )}
          </div>
          {deleting === p.name && (
            <div className="bAsk bInline" role="alertdialog" aria-label={`Delete ${p.name}?`}>
              <ChoiceList
                question={`Delete profile ${p.name}?`}
                context={
                  <span className="muted small">
                    Its logins, cookies and storage are deleted from {host}
                    {p.windows ? `, and its ${p.windows} open window${p.windows > 1 ? "s close" : " closes"}` : ""}. This cannot be undone.
                  </span>
                }
                choices={[
                  { id: "delete", label: `Delete ${p.name}` },
                  { id: "keep", label: "Keep it", muted: true },
                ]}
                onPick={(id) => (id === "keep" ? setDeleting(null) : void act(() => deleteProfile(host, p.name)).then(() => setDeleting(null)))}
                onCancel={() => setDeleting(null)}
              />
            </div>
          )}
          <div className="bAgents" role="group" aria-label={`Agents allowed in ${p.name}`}>
            <span className="muted small">Agents that may use it without asking:</span>
            {agentChoices(hostAgents, p.agents).map((a) => (
              <label key={a.name} className="bAgent">
                <input
                  type="checkbox"
                  checked={a.allowed}
                  onChange={(e) =>
                    void act(() => patchProfile(host, p.name, { agents: e.target.checked ? [...p.agents, a.name] : p.agents.filter((x) => x !== a.name) }))
                  }
                />
                {a.name}
              </label>
            ))}
            {hostAgents.length === 0 && p.agents.length === 0 && <span className="muted small">none (this host runs no agents)</span>}
          </div>
        </div>
      ))}
      {err && (
        <div className="bChooseErr" role="alert">
          {err}
        </div>
      )}
    </div>
  );
}

/** An agent asking to use a profile its agent is not allowed in: the person's answer. */
export function ProfileAsk({ ask, profile, send, who }: { ask: { id: string; detail: string }; profile?: string; who: React.ReactNode; send: (m: object) => void }) {
  return (
    <div className="bAsk claim" role="alertdialog" aria-label="An agent asks to use this profile">
      <ChoiceList
        question={
          <span className="bClaimHead">
            {who}
            <span> wants to use browser profile {profile ?? "?"}</span>
          </span>
        }
        context={<span className="muted small">{ask.detail}</span>}
        choices={[
          { id: "once", label: "Allow once" },
          { id: "always", label: "Always for this agent" },
          { id: "refuse", label: "Refuse", muted: true },
        ]}
        onPick={(choice) => send({ t: "answer", id: ask.id, choice })}
        autoFocus={false}
      />
    </div>
  );
}
