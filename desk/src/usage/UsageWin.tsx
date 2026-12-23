// The Usage & Cost window (desk/src/store.ts Win kind "usage"): the
// host's spend in the person's window, its total partitioned by context,
// then ask, then chat (docs/product.md "Spend is partitioned by chat";
// SpendViews.tsx), and, folded under it, what a session, a run or a
// period cost in tokens, fetched from the host's /usage route
// (internal/acpgw/usage.go) and shown as the ledger reported it. The
// window adds no figure of its own: a figure with no costed round reads
// "not reported", and a token count the route did not send has no row.

import { useEffect, useState } from "react";
import * as store from "../store";
import { fetchUsage, figureRows, figureTitle, mixedNote, sessionsOnHost, type UsageChoice, type UsageTotals } from "./usage";
import { useHostSpend } from "./spend";
import { useSpendWindow, useWindowBounds, windowName } from "./spendwindow";
import { SpendReport, WindowChoice } from "./SpendViews";

/** A datetime-local value as RFC 3339, or "" when it is not a time. */
const toRFC3339 = (v: string) => {
  const t = v ? new Date(v).toISOString() : "";
  return Number.isNaN(Date.parse(t)) ? "" : t;
};

export function UsageWin({ host }: { host: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const sessions = store.useStore((s) => s.sessions);
  const [kind, setKind] = useState<"session" | "run" | "period">("session");
  const [session, setSession] = useState("");
  const [turn, setTurn] = useState("1");
  const [since, setSince] = useState("");
  const [until, setUntil] = useState("");
  const [round, setRound] = useState(0);
  const [totals, setTotals] = useState<UsageTotals | undefined>();
  const [error, setError] = useState<string | undefined>();
  const [loading, setLoading] = useState(false);

  const known = sessionsOnHost(host, sessions as any);
  useEffect(() => {
    if (!session && known[0]) setSession(known[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [host, known.map((k) => k.id).join(",")]);

  const choice: UsageChoice | undefined =
    kind === "session" && session.trim()
      ? { kind: "session", session: session.trim() }
      : kind === "run" && session.trim() && /^\d+$/.test(turn.trim()) && Number(turn) >= 1
        ? { kind: "run", session: session.trim(), turn: Number(turn) }
        : kind === "period" && toRFC3339(since) && (!until || toRFC3339(until))
          ? { kind: "period", since: toRFC3339(since), ...(until ? { until: toRFC3339(until) } : {}) }
          : undefined;
  const periodBad = kind === "period" && since && until && toRFC3339(since) && toRFC3339(until) && !(toRFC3339(until) > toRFC3339(since));

  useEffect(() => {
    if (!choice) {
      setTotals(undefined);
      setError(undefined);
      setLoading(false);
      return;
    }
    let live = true;
    setLoading(true);
    setError(undefined);
    fetchUsage(host, choice)
      .then((t) => {
        if (live) {
          setTotals(t);
          setLoading(false);
        }
      })
      .catch((e: unknown) => {
        if (live) {
          setTotals(undefined);
          setError(e instanceof Error ? e.message : "usage could not be read");
          setLoading(false);
        }
      });
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [host, JSON.stringify(choice), round]);

  const w = useSpendWindow();
  const bounds = useWindowBounds(w);
  const hostSpend = useHostSpend(host, bounds, round);

  return (
    <div className="pane">
      <div className="spendWin">
        <h3>Spend · {windowName(w)}</h3>
        <WindowChoice w={w} />
        {hosts.length > 1 && (
          <label>
            Host{" "}
            <select aria-label="Host" value={host} onChange={(e) => store.openUsage(e.target.value)}>
              {hosts.map((h) => (
                <option key={h.name} value={h.name}>
                  {h.name}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      <SpendReport host={host} w={w} spend={hostSpend.spend} error={hostSpend.error} />
      <details className="usageFigures">
        <summary>Tokens by session, run or period</summary>
        <div>
          <div role="group" aria-label="Figure">
            {(["session", "run", "period"] as const).map((k) => (
              <button key={k} aria-pressed={kind === k} className={kind === k ? "primary" : ""} onClick={() => setKind(k)}>
                {k === "session" ? "Session" : k === "run" ? "Run" : "Period"}
              </button>
            ))}
          </div>
          <button onClick={() => setRound((r) => r + 1)}>Refresh</button>
        </div>

        {kind !== "period" && (
          <div>
            {known.length > 0 && (
              <label>
                Session{" "}
                <select aria-label="Known session" value={known.some((k) => k.id === session) ? session : ""} onChange={(e) => setSession(e.target.value)}>
                  <option value="">Choose a session…</option>
                  {known.map((k) => (
                    <option key={k.id} value={k.id}>
                      {k.name} ({k.id})
                    </option>
                  ))}
                </select>
              </label>
            )}
            <label>
              Session id <input aria-label="Session id" value={session} onChange={(e) => setSession(e.target.value)} placeholder="session id" />
            </label>
            {kind === "run" && (
              <label>
                Turn <input aria-label="Turn" type="number" min={1} value={turn} onChange={(e) => setTurn(e.target.value)} />
              </label>
            )}
          </div>
        )}

        {kind === "period" && (
          <div>
            <label>
              Since <input aria-label="Since" type="datetime-local" value={since} onChange={(e) => setSince(e.target.value)} />
            </label>
            <label>
              Until <input aria-label="Until" type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />
            </label>
          </div>
        )}

        {!choice && !periodBad && <p className="muted">{kind === "period" ? "Choose a start time to read the period." : "Choose a session to read its usage."}</p>}
        {periodBad && <p className="err">Until must be after since.</p>}
        {loading && <p className="muted">Loading usage…</p>}
        {error && !loading && <p className="err">{error}</p>}
        {totals && !loading && !error && (
          <>
            <h3>{choice ? figureTitle(choice) : "Usage"}</h3>
            <table aria-label="Usage figure">
              <tbody>
                {figureRows(totals).map((r) => (
                  <tr key={r.label}>
                    <th scope="row">{r.label}</th>
                    <td>{r.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {mixedNote(totals) && <p className="muted small">{mixedNote(totals)}</p>}
            {totals.cost === undefined && <p className="muted small">Cost: not reported — no round in this figure reported a cost.</p>}
          </>
        )}
      </details>
    </div>
  );
}
