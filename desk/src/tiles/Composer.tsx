// The composer's row by icon (docs/dun-acp.md, "The composer's bar";
// docs/mockups/composer.html, composer-mobile.html): the computer (files,
// terminal, browser), the background jobs in the middle, the done-when
// check, the model's weight, the plan, the context and cost. Each icon's
// tooltip and label say its value; nothing opens by itself. On the
// desktop a menu opens above its icon, on the phone as a sheet above the
// composer over the dimmed log (phone.css). The list menus are CBar's
// MoreMenu behind their own icon; the model, the plan and the jobs are a
// small panel (Pop).

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { askTitle, type ConfigOption, type Session } from "../session";
import * as store from "../store";
import { currentName, grouped } from "../forms/settings";
import { configRow } from "../forms/Settings";
import { MoreMenu } from "./CBar";
import { openFiles } from "../editor/open";
import { openTerminal } from "../term/open";
import type { Row } from "./cbar";
import { NONE, approvalKey, loosens, sandboxesOf, type Sandboxes } from "../sandbox";
import { SandboxConfirm } from "../SandboxConfirm";
import { asksFirst, dataLine, filterChoices, jobDetail, jobLine, jobMark, jobTime, noZdr, running, usageNums, weightLabel, type DoneWhen, type Weight } from "./composer";

const Svg = ({ children }: { children: ReactNode }) => (
  <svg viewBox="0 0 24 24" aria-hidden="true">
    {children}
  </svg>
);
export const IconPc = () => (
  <Svg>
    <rect x="3" y="4.5" width="18" height="12" rx="1.8" />
    <path d="M9 20h6M12 16.5V20" />
  </Svg>
);
export const IconCheck = () => (
  <Svg>
    <circle cx="12" cy="12" r="8.5" />
    <path d="M8 12.3l2.7 2.7L16 9.6" />
  </Svg>
);
/** A kettlebell: the handle's arc over a weighted body. */
export const IconWeight = () => (
  <Svg>
    <path d="M9 8.5a3 3 0 1 1 6 0" />
    <path d="M7.2 9h9.6l2 10.5H5.2z" />
  </Svg>
);
export const IconPlan = () => (
  <Svg>
    <path d="M4 6.5l1.5 1.5L8 5.5M11 7h9M4 12.5l1.5 1.5L8 11.5M11 13h9M5 18.5h2M11 19h9" />
  </Svg>
);

const Count = ({ n }: { n?: string }) => (n ? <span className="cCount">{n}</span> : null);
const Dot = ({ on, title }: { on: boolean; title?: string }) => (on ? <span className="cDot" title={title} /> : null);

/** An icon and its panel: opens on a click, closes on Esc (the focus back
 *  on the icon), a click away or the dim behind a phone's sheet. */
export function Pop({
  icon,
  label,
  title,
  name,
  badge,
  right,
  center,
  className,
  children,
}: {
  icon: ReactNode;
  label: string;
  title?: string;
  name: string;
  badge?: ReactNode;
  right?: boolean;
  center?: boolean;
  className?: string;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLSpanElement>(null);
  const btn = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) btn.current?.focus();
  };
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [open]);
  // Opened, the panel's first field (or the panel) has the focus.
  useLayoutEffect(() => {
    if (open) (panel.current?.querySelector<HTMLElement>("input, [data-first]") ?? panel.current)?.focus({ preventScroll: true });
  }, [open]);
  return (
    <span className="tmenuBox" ref={box}>
      <button
        ref={btn}
        type="button"
        className={className ?? "cIcon" + (badge ? " cWide" : "") + (open ? " on" : "")}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={title ?? label}
        onClick={() => setOpen(!open)}
      >
        {icon}
        {badge}
      </button>
      {open && <div className="cDim" aria-hidden="true" onClick={() => close(false)} />}
      {open && (
        <div
          className={"cPop" + (right ? " cRight" : center ? " cMid" : "")}
          role="dialog"
          aria-label={name}
          tabIndex={-1}
          ref={panel}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              close(true);
            }
          }}
        >
          {children(() => close(true))}
        </div>
      )}
    </span>
  );
}

/** The computer's rows: files and a terminal in the session's folder, its
 *  browser when it holds one, and what the bar folded into it. */
export function pcRows(s: Session, browser: Row | null): Row[] {
  const rows: Row[] = [
    { kind: "action", label: "Files", hint: s.cwd, onSelect: () => openFiles(s.workspace, s.cwd) },
    { kind: "action", label: "Terminal", hint: "new, in " + s.cwd, onSelect: () => openTerminal(s.workspace, s.cwd, "new", true) },
  ];
  if (browser) rows.push(browser);
  return rows;
}

export function PcMenu({ s, rows, browser }: { s: Session; rows: Row[]; browser: boolean }) {
  const what = browser ? "files, terminal, browser" : "files, terminal";
  return <MoreMenu rows={rows} icon={<IconPc />} label={`This computer: ${what} in ${s.cwd}`} title={`This computer: ${what} in ${s.cwd}`} name="This computer" />;
}

/** Done when: Run until's choices, the turn cap (a row that opens its
 *  choices). */
export function checkRows(s: Session, d: DoneWhen): Row[] {
  const busy = (o: ConfigOption) => s.configBusy?.includes(o.id) ?? false;
  const choices = (o: ConfigOption): Row[] => {
    if (o.type === "boolean") return [{ kind: "check", label: o.name, checked: o.current, disabled: busy(o), onSelect: () => void store.setConfig(s.key, o.id, !o.current) }];
    const rows: Row[] = [{ kind: "head", label: o.name + (busy(o) ? " · switching…" : "") }];
    if (!o.choices.some((c) => c.value === o.current)) rows.push({ kind: "check", radio: true, label: o.current, checked: true, onSelect: () => {} });
    for (const c of o.choices) rows.push({ kind: "check", radio: true, label: c.name, hint: c.description, checked: c.value === o.current, disabled: busy(o), onSelect: () => void store.setConfig(s.key, o.id, c.value) });
    return rows;
  };
  const rows: Row[] = [];
  if (d.mode) rows.push(...choices(d.mode));
  if (d.pending) rows.push({ kind: "info", label: "The next message you send is the goal." });
  if (d.cap) rows.push({ kind: "sep" }, configRow(d.cap, s.key, busy(d.cap))); // its choices one step in: "Turn cap: 20 ›"
  return rows;
}

/** Done when as rows of ⋮: each option a sub-list. */
export function checkMoreRows(s: Session, d: DoneWhen): Row[] {
  const busy = (o: ConfigOption) => s.configBusy?.includes(o.id) ?? false;
  const rows: Row[] = [];
  if (d.mode) rows.push(configRow(d.mode, s.key, busy(d.mode)));
  if (d.cap) rows.push(configRow(d.cap, s.key, busy(d.cap)));
  return rows;
}

/** The agent's modes as rows: one radio each, its description beside it. */
export function modeRows(s: Session): Row[] {
  return s.modes.map((m) => ({ kind: "check", radio: true, label: m.name, hint: m.description, checked: m.id === s.mode, onSelect: () => void store.setMode(s.key, m.id) }));
}

/** The mode as a row of ⋮: "Mode: Research ›". */
export function modeMoreRow(s: Session, name: string): Row {
  return { kind: "sub", label: "Mode", value: name, rows: modeRows(s) };
}

/** The mode on the bar: its name as plain text (the signal), the modes
 *  behind it. */
export function ModeMenu({ s, m }: { s: Session; m: { name: string; label: string } }) {
  return <MoreMenu rows={modeRows(s)} icon={<span className="cModeName">{m.name}</span>} label={m.label} title={m.label} name="Mode" right />;
}

export function CheckMenu({ s, d }: { s: Session; d: DoneWhen }) {
  return (
    <MoreMenu
      rows={checkRows(s, d)}
      icon={<IconCheck />}
      label={d.label}
      title={d.label}
      name="Done when"
      right
      badge={
        d.count || d.pending ? (
          <>
            <Dot on={d.pending} />
            <Count n={d.count} />
          </>
        ) : undefined
      }
    />
  );
}

/** The model's type-ahead: a field that filters the choices by any part
 *  of their name or group; ↑ ↓ move, Enter picks, Esc closes. A model
 *  marked "no ZDR" (it cannot honour zero data retention) is asked about
 *  first: Cancel, or "Use it without ZDR", the person's confirmation of
 *  that pick (docs/dun-acp.md "The data policy"); one the person blessed
 *  ("no ZDR · blessed") is used at once. */
export function ModelPick({ o, skey, busy }: { o: ConfigOption & { type: "select" }; skey: string; busy: boolean }) {
  const [q, setQ] = useState("");
  const [ask, setAsk] = useState<{ value: string; warn: string } | null>(null);
  const shown = filterChoices(o.choices, q);
  const cur = shown.findIndex((c) => c.value === o.current);
  const [at, setAt] = useState(cur >= 0 ? cur : 0);
  const list = useRef<HTMLUListElement>(null);
  const id = "mp-" + skey.replace(/[^\w-]/g, "_") + "-" + o.id;
  const i = Math.min(at, Math.max(0, shown.length - 1));
  useEffect(() => {
    const el = list.current?.querySelector<HTMLElement>(`[data-i="${i}"]`);
    el?.scrollIntoView?.({ block: "nearest" });
  }, [i]);
  const pick = (v: string) => {
    if (busy) return;
    const c = o.choices.find((x) => x.value === v);
    const nz = v !== o.current ? asksFirst(c) : null;
    if (nz) {
      setAsk({ value: v, warn: nz.warn });
      return;
    }
    void store.setConfig(skey, o.id, v);
    setQ("");
  };
  if (ask)
    return (
      <div className="cModel cZdrAsk" role="alertdialog" aria-label="Without zero data retention" aria-describedby={id + "-warn"}>
        <span className="cZdrWarn" id={id + "-warn"}>
          {ask.warn}
        </span>
        <span className="cZdrBtns">
          <button type="button" onClick={() => setAsk(null)}>
            Cancel
          </button>
          <button
            type="button"
            className="primary"
            data-first
            onClick={() => {
              void store.setConfig(skey, o.id, ask.value, { dun: { withoutZdr: true } });
              setAsk(null);
              setQ("");
            }}
          >
            Use it without ZDR
          </button>
        </span>
      </div>
    );
  return (
    <div className="cModel">
      <input
        type="text"
        role="combobox"
        aria-label={o.name}
        aria-expanded={true}
        aria-controls={id}
        aria-activedescendant={shown.length ? `${id}-${i}` : undefined}
        aria-autocomplete="list"
        placeholder={busy ? "switching…" : currentName(o)}
        value={q}
        disabled={busy}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => {
          setQ(e.target.value);
          setAt(0);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            if (shown.length) setAt((i + (e.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length);
          } else if (e.key === "Enter") {
            e.preventDefault(); // not the composer's submit
            if (shown[i]) pick(shown[i].value);
          }
        }}
      />
      <ul className="cModelList" role="listbox" id={id} aria-label={o.name} ref={list}>
        {shown.map((c, n) => (
          <li
            key={c.value}
            id={`${id}-${n}`}
            data-i={n}
            role="option"
            aria-selected={n === i}
            className={(n === i ? "at" : "") + (c.value === o.current ? " cur" : "")}
            onMouseDown={(e) => e.preventDefault()}
            onMouseEnter={() => setAt(n)}
            onClick={() => pick(c.value)}
            title={c.description}
          >
            <span className="cModelName">{c.name}</span>
            {noZdr(c) && <span className="cMoreHint cNoZdr">{noZdr(c)!.mark}</span>}
            {c.group && <span className="cMoreHint">{c.group}</span>}
          </li>
        ))}
        {shown.length === 0 && <li className="cModelNone">No model has “{q}”</li>}
      </ul>
    </div>
  );
}

/** The sandbox (sandbox.ts): a stricter one goes at once; a
 *  looser one is confirmed first, with the passkey or the code. */
function SandboxPick({ o, s, busy }: { o: ConfigOption; s: Session; busy: boolean }) {
  const [asking, setAsking] = useState<{ name: string; p: Sandboxes } | null>(null);
  if (o.type !== "select") return null;
  const cur = o.current || NONE;
  const pick = async (name: string) => {
    setAsking(null);
    if (name === cur) return;
    if (!loosens(cur, name)) return void store.setConfig(s.key, o.id, name);
    try {
      const p = await sandboxesOf(s.host);
      if (p) setAsking({ name, p });
      else void store.setConfig(s.key, o.id, name);
    } catch (e) {
      store.toast(`${o.name}: ${(e as Error).message}`);
    }
  };
  return (
    <div className="cChoices" role="radiogroup" aria-label={o.name}>
      <span className="cPopHead">{o.name + (busy ? " · switching…" : "")}</span>
      {o.choices.map((c) => (
        <button key={c.value} type="button" role="radio" aria-checked={c.value === cur} className={c.value === cur ? "on" : ""} disabled={busy} title={c.description} onClick={() => void pick(c.value)}>
          {c.name}
        </button>
      ))}
      {asking && (
        <SandboxConfirm
          host={s.host}
          agent={s.agent}
          session={s.id}
          from={cur}
          name={asking.name}
          p={asking.p}
          onCancel={() => setAsking(null)}
          onConfirmed={(req) => {
            setAsking(null);
            void store.setConfig(s.key, o.id, asking.name, { dun: { [approvalKey(o.id)]: req } });
          }}
        />
      )}
    </div>
  );
}

/** A short choice list (thinking, an agent's other option). */
function Choices({ o, skey, busy }: { o: ConfigOption; skey: string; busy: boolean }) {
  if (o.type === "boolean")
    return (
      <label className="cChoiceBool">
        <input type="checkbox" checked={o.current} disabled={busy} onChange={(e) => void store.setConfig(skey, o.id, e.target.checked)} />
        {o.name}
      </label>
    );
  return (
    <div className="cChoices" role="radiogroup" aria-label={o.name}>
      <span className="cPopHead">{o.name + (busy ? " · switching…" : "")}</span>
      {grouped(o.choices).flatMap(([, cs]) =>
        cs.map((c) => (
          <button
            key={c.value}
            type="button"
            role="radio"
            aria-checked={c.value === o.current}
            className={c.value === o.current ? "on" : ""}
            disabled={busy}
            title={c.description}
            onClick={() => void store.setConfig(skey, o.id, c.value)}
          >
            {c.name}
          </button>
        )),
      )}
    </div>
  );
}

export function WeightPop({ s, w }: { s: Session; w: Weight }) {
  const busy = (o: ConfigOption) => s.configBusy?.includes(o.id) ?? false;
  const u = s.usage ? usageNums(s.usage) : null;
  return (
    <Pop icon={<IconWeight />} label={weightLabel(w, s.usage)} name="Model and thinking" right badge={w.data === "off" ? <Dot on title="Not zero data retention: your choice of model" /> : undefined}>
      {() => (
        <>
          <span className="cPopHead">Model and thinking</span>
          {w.models.map((o) => (o.type === "select" ? <ModelPick key={o.id} o={o} skey={s.key} busy={busy(o)} /> : <Choices key={o.id} o={o} skey={s.key} busy={busy(o)} />))}
          {[...w.levels, ...w.rest].map((o) => (
            <Choices key={o.id} o={o} skey={s.key} busy={busy(o)} />
          ))}
          {w.sandbox && <SandboxPick o={w.sandbox} s={s} busy={busy(w.sandbox)} />}
          {w.data && <span className={"cPopData" + (w.data === "off" ? " off" : "")}>{dataLine(w.data, w.models[0] ? currentName(w.models[0]) : "this model", w.blessed)}</span>}
          {s.usage?.answeredBy && <span className="cPopData">answered by {s.usage.answeredBy}</span>}
          {u && <span className="cPopFoot">{u.title}</span>}
        </>
      )}
    </Pop>
  );
}

const planMark = (st: string) => (st === "completed" ? "✓" : st === "in_progress" ? "▸" : "○");

export function PlanPop({ s, count, label }: { s: Session; count: string; label: string }) {
  return (
    <Pop
      icon={<IconPlan />}
      label={label}
      name="Plan"
      right
      badge={
        <>
          <Dot on={!!s.ask} />
          <Count n={count} />
        </>
      }
    >
      {() => (
        <>
          <span className="cPopHead">Plan · {count.replace("/", " of ")}</span>
          {s.ask && <span className="cPopAsk">● {askTitle(s.ask)}</span>}
          <ol className="cPlan">
            {s.plan.map((p, i) => (
              <li key={i} className={p.status}>
                <span className="cPlanMark">{planMark(p.status)}</span>
                <span>{p.content}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </Pop>
  );
}

/** Now, a second at a time while on: a running job's time. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

/** The middle: a quiet line per running job, or (compact, the phone) the
 *  count; a click lists them all with the ones ended lately. */
export function Jobs({ s, compact }: { s: Session; compact?: boolean }) {
  const run = running(s.jobs);
  const now = useNow(run.length > 0);
  if (run.length === 0) return null;
  const label = `Background jobs: ${run.length} running: ${run.map((j) => jobLine(j, now)).join("; ")}`;
  return (
    <Pop
      className="cJobs"
      icon={
        compact ? (
          <span className="cJob">
            <span className="cSpin">◐</span> {run.length}
          </span>
        ) : (
          run.map((j) => (
            <span key={`${j.owner}:${j.id}`} className="cJob">
              <span className="cSpin">◐</span>
              <span className="cJobCmd">{j.cmd}</span>
              {jobTime(j, now) && <span>· {jobTime(j, now)}</span>}
            </span>
          ))
        )
      }
      label={label}
      name="Background jobs"
      center
    >
      {() => (
        <>
          <span className="cPopHead">Background jobs · {run.length} running</span>
          <ul className="cJobList">
            {(s.jobs ?? []).map((j) => (
              <li key={`${j.owner}:${j.id}`} className={j.state}>
                <span>
                  <span className={j.state === "running" ? "cSpin" : "cJobMark"}>{jobMark(j)}</span> {j.cmd}
                </span>
                <span className="cJobDetail">{jobDetail(j, now)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Pop>
  );
}

/** Jobs as a row of ⋮: a sub-list of their lines. */
export function jobsRow(s: Session, now = Date.now()): Row {
  const run = running(s.jobs);
  return { kind: "sub", label: "Background jobs", value: `${run.length} running`, rows: (s.jobs ?? []).map((j) => ({ kind: "info", label: `${jobMark(j)} ${j.cmd} · ${jobDetail(j, now)}` })) };
}

/** The plan as a row of ⋮. */
export function planRow(s: Session, count: string): Row {
  return { kind: "sub", label: "Plan", value: count, rows: s.plan.map((p) => ({ kind: "info", label: `${planMark(p.status)} ${p.content}` })) };
}

/** Context and cost, just before Send: the whole percent, then the tokens
 *  used over the cost in two short lines; compact, the percent alone. */
export function UsageStack({ s, compact }: { s: Session; compact?: boolean }) {
  if (!s.usage) return null;
  const u = usageNums(s.usage);
  return (
    <span
      className={"cUsage " + u.level}
      title={u.title}
      role="meter"
      aria-label={u.title}
      aria-valuemin={0}
      aria-valuemax={s.usage.size}
      aria-valuenow={s.usage.used}
      aria-valuetext={`${u.pct} of the context`}
    >
      <span className="cUsagePct">{u.pct}</span>
      {!compact && (
        <span className="cUsageNums">
          <span className="cUsageUsed">{u.used}</span>
          {u.cost && <span>{u.cost}</span>}
        </span>
      )}
    </span>
  );
}
