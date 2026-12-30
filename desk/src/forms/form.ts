// An agent's form (ACP elicitation/create, form mode) as fields the desk
// renders, and the answer it sends. Pure, so it is unit-tested.
//
// ACP's requested schema is a flat object of fields: string (with a
// format, or an enum, or oneOf {const, title}), number, integer, boolean,
// and array of an enum (enum, or anyOf {const, title}) for several
// choices. dun marks a free-text field shown with the choices as the
// custom answer (_meta._askUserQuestionCustomAnswer, as JetBrains Air's
// agent does); words typed there win over the pick. A secret (dun's
// _meta.secret) is a password field; its value lives in the form's own
// component state, never in the store (docs/dun-acp.md "Forms and session
// settings").

export interface Choice {
  value: string;
  label: string;
  detail?: string; // one line of what it means (a oneOf entry's description, or _meta.dun.details)
}

interface Base {
  name: string;
  title: string;
  description?: string;
  required: boolean;
}

export type Field =
  | (Base & {
      kind: "text";
      default?: string;
      secret: boolean;
      format?: "email" | "uri" | "date" | "date-time";
      minLength?: number;
      maxLength?: number;
      pattern?: string;
      custom: boolean; // the custom answer: shown with the choices
      fallback?: string; // a type the desk does not know, asked as text
    })
  | (Base & { kind: "choice"; choices: Choice[]; default?: string })
  | (Base & { kind: "multi"; choices: Choice[]; default: string[]; minItems?: number; maxItems?: number })
  | (Base & { kind: "boolean"; default?: boolean })
  | (Base & { kind: "number"; integer: boolean; default?: number; minimum?: number; maximum?: number });

export interface Form {
  message: string;
  title?: string;
  fields: Field[];
  /** The custom-answer field's name and the choice field it goes with. */
  custom?: { field: string; with: string };
  /** Why the form cannot be shown: only Decline and Cancel are offered. */
  unusable?: string;
}

export type Value = string | string[] | boolean;
export type Values = Record<string, Value>;

const str = (v: unknown): string | undefined => (typeof v === "string" ? v : undefined);
const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const obj = (v: unknown): Record<string, any> | undefined => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, any>) : undefined);

/** A secret field: marked in _meta as dun marks a key, JSON Schema's
 *  writeOnly, or a password format. The gateway redacts the same
 *  (internal/acpgw/forms.go isSecretField). */
export function isSecret(p: any): boolean {
  const m = obj(p?._meta);
  return p?.writeOnly === true || p?.format === "password" || m?.secret === true || obj(m?.dun)?.secret === true;
}

/** dun's (and JetBrains Air's) custom-answer field. */
export function isCustom(p: any): boolean {
  const m = obj(p?._meta);
  return m?._askUserQuestionCustomAnswer === true || obj(obj(m?.jetbrains)?.air)?.customAnswer === true;
}

function choicesOf(p: any): Choice[] | undefined {
  if (Array.isArray(p?.enum)) {
    const names = Array.isArray(p.enumNames) ? p.enumNames : [];
    return p.enum.filter((v: unknown) => typeof v === "string").map((v: string, i: number) => ({ value: v, label: str(names[i]) ?? v }));
  }
  const titled = Array.isArray(p?.oneOf) ? p.oneOf : Array.isArray(p?.anyOf) ? p.anyOf : undefined;
  if (titled) {
    const cs = titled.filter((o: any) => typeof o?.const === "string").map((o: any) => ({ value: o.const, label: str(o.title) ?? o.const, ...(str(o.description) ? { detail: str(o.description) } : {}) }));
    return cs.length ? cs : undefined;
  }
  return undefined;
}

const formats = new Set(["email", "uri", "date", "date-time"]);

/** One property of the schema as a field. */
export function fieldOf(name: string, p: any, required: boolean): Field {
  const base = { name, title: str(p?.title) || name, description: str(p?.description), required };
  switch (p?.type) {
    case "string": {
      const choices = choicesOf(p);
      if (choices) {
        const d = str(p.default);
        return { ...base, kind: "choice", choices, default: d !== undefined && choices.some((c) => c.value === d) ? d : undefined };
      }
      const format = str(p.format);
      return {
        ...base,
        kind: "text",
        default: isSecret(p) ? undefined : str(p.default),
        secret: isSecret(p),
        format: format && formats.has(format) ? (format as "email") : undefined,
        minLength: num(p.minLength),
        maxLength: num(p.maxLength),
        pattern: str(p.pattern),
        custom: isCustom(p),
      };
    }
    case "array": {
      const choices = choicesOf(p.items);
      if (choices) {
        const d = Array.isArray(p.default) ? p.default.filter((v: unknown) => typeof v === "string" && choices.some((c) => c.value === v)) : [];
        return { ...base, kind: "multi", choices, default: d, minItems: num(p.minItems), maxItems: num(p.maxItems) };
      }
      break;
    }
    case "boolean":
      return { ...base, kind: "boolean", default: typeof p.default === "boolean" ? p.default : undefined };
    case "number":
    case "integer":
      return { ...base, kind: "number", integer: p.type === "integer", default: num(p.default), minimum: num(p.minimum), maximum: num(p.maximum) };
  }
  const t = typeof p?.type === "string" ? p.type : "unknown";
  return { ...base, kind: "text", secret: isSecret(p), custom: false, fallback: t };
}

/** elicitation/create's params as a form. */
export function formOf(params: any): Form {
  const message = str(params?.message) ?? "";
  if (params?.mode && params.mode !== "form") {
    return { message, fields: [], unusable: `This desk shows forms only; the agent asked for a ${String(params.mode)} answer.` };
  }
  const schema = obj(params?.requestedSchema);
  const props = obj(schema?.properties);
  if (!schema || !props) return { message, fields: [], unusable: "The agent's form has no fields this desk can read." };
  const req = new Set(Array.isArray(schema.required) ? schema.required : []);
  const fields = Object.entries(props).map(([k, p]) => fieldOf(k, p, req.has(k)));
  const f: Form = { message, title: str(schema.title), fields };
  // The custom answer goes with the first choice field, shown below it.
  const custom = fields.find((x) => x.kind === "text" && x.custom);
  const choice = fields.find((x) => x.kind === "choice" || x.kind === "multi");
  if (custom && choice) {
    f.custom = { field: custom.name, with: choice.name };
    // Shown in place: right after its choices.
    const rest = fields.filter((x) => x !== custom);
    rest.splice(rest.indexOf(choice) + 1, 0, custom);
    f.fields = rest;
  }
  return f;
}

/**
 * A form that is the person's question (dun's ask_user, dunctl ask:
 * internal/acp/elicit.go, its "answer" field), not a form the turn needs
 * typed into (a key, /login's fields: internal/acp/form.go) nor dun's own
 * file-access question (its "answer" is the allow scopes) or model
 * approval (Allow once, Allow for this session, Deny: harness
 * modelgate.go), which are cards in the chat while open. The person's
 * question goes to Waiting on you, not the chat (docs/asks.md "Where an
 * ask renders"). schema: the request's requestedSchema, or a log line's.
 */
export function isPersonAsk(schema: any): boolean {
  const props = obj(obj(schema)?.properties);
  const ans = obj(props?.answer);
  if (!props || !ans) return false;
  if (Object.values(props).some(isSecret)) return false;
  const opts = Array.isArray(ans.enum) ? ans.enum : Array.isArray(obj(ans.items)?.enum) ? ans.items.enum : [];
  // The file-access allow (internal/acp/elicit.go allowChoices); a model
  // approval (internal/modelperm Options).
  return !opts.includes("yes, this session") && !opts.includes("Allow for this session");
}

/** The values a form starts with: its defaults. */
export function initialValues(f: Form): Values {
  const v: Values = {};
  for (const x of f.fields) {
    switch (x.kind) {
      case "text":
        v[x.name] = x.default ?? "";
        break;
      case "choice":
        v[x.name] = x.default ?? "";
        break;
      case "multi":
        v[x.name] = [...x.default];
        break;
      case "boolean":
        v[x.name] = x.default ?? false;
        break;
      case "number":
        v[x.name] = x.default === undefined ? "" : String(x.default);
        break;
    }
  }
  return v;
}

/** Whether the custom answer has words: then it wins over the pick. */
export function customTyped(f: Form, v: Values): boolean {
  return !!f.custom && typeof v[f.custom.field] === "string" && (v[f.custom.field] as string).trim() !== "";
}

const emailRe = /^[^\s@]+@[^\s@]+$/;

/** What is wrong with each field, by name; empty when it can be sent. */
export function validate(f: Form, v: Values): Record<string, string> {
  const errs: Record<string, string> = {};
  const custom = customTyped(f, v);
  for (const x of f.fields) {
    const val = v[x.name];
    switch (x.kind) {
      case "text": {
        const s = typeof val === "string" ? (x.secret ? val : val.trim()) : "";
        if (!s) {
          if (x.required) errs[x.name] = "Required";
          break;
        }
        if (x.minLength !== undefined && s.length < x.minLength) errs[x.name] = `At least ${x.minLength} characters`;
        else if (x.maxLength !== undefined && s.length > x.maxLength) errs[x.name] = `At most ${x.maxLength} characters`;
        else if (x.format === "email" && !emailRe.test(s)) errs[x.name] = "Not an email address";
        else if (x.format === "uri" && !/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(s)) errs[x.name] = "Not a URI";
        else if (x.pattern) {
          try {
            if (!new RegExp(x.pattern, "u").test(s)) errs[x.name] = "Not in the form asked for";
          } catch {
            // a pattern the browser cannot read is not held against the answer
          }
        }
        break;
      }
      case "choice":
        if (x.required && !val && !(custom && f.custom?.with === x.name)) errs[x.name] = "Pick one";
        break;
      case "multi": {
        const n = Array.isArray(val) ? val.length : 0;
        if (custom && f.custom?.with === x.name) break;
        if (x.required && n === 0) errs[x.name] = "Pick at least one";
        else if (x.minItems !== undefined && n > 0 && n < x.minItems) errs[x.name] = `Pick at least ${x.minItems}`;
        else if (x.maxItems !== undefined && n > x.maxItems) errs[x.name] = `Pick at most ${x.maxItems}`;
        break;
      }
      case "number": {
        const s = typeof val === "string" ? val.trim() : "";
        if (!s) {
          if (x.required) errs[x.name] = "Required";
          break;
        }
        const n = Number(s);
        if (!Number.isFinite(n)) errs[x.name] = "Not a number";
        else if (x.integer && !Number.isInteger(n)) errs[x.name] = "A whole number";
        else if (x.minimum !== undefined && n < x.minimum) errs[x.name] = `At least ${x.minimum}`;
        else if (x.maximum !== undefined && n > x.maximum) errs[x.name] = `At most ${x.maximum}`;
        break;
      }
    }
  }
  return errs;
}

/** An accepted form's content: each field with a value, typed as the
 *  schema says. With the custom answer typed, a single choice it goes
 *  with is left out (the words are the answer); several choices are sent
 *  with the words (dun joins them, as its TUI does). */
export function contentOf(f: Form, v: Values): Record<string, string | number | boolean | string[]> {
  const out: Record<string, string | number | boolean | string[]> = {};
  const custom = customTyped(f, v);
  for (const x of f.fields) {
    const val = v[x.name];
    if (custom && f.custom?.with === x.name && x.kind === "choice") continue;
    switch (x.kind) {
      case "text": {
        const s = typeof val === "string" ? (x.secret ? val : val.trim()) : "";
        if (!s) break;
        out[x.name] = x.format === "date-time" ? isoDateTime(s) : s;
        break;
      }
      case "choice":
        if (typeof val === "string" && val) out[x.name] = val;
        break;
      case "multi":
        if (Array.isArray(val) && (val.length > 0 || x.required)) out[x.name] = val;
        break;
      case "boolean":
        out[x.name] = val === true;
        break;
      case "number": {
        const s = typeof val === "string" ? val.trim() : "";
        if (s && Number.isFinite(Number(s))) out[x.name] = Number(s);
        break;
      }
    }
  }
  return out;
}

/** A datetime-local input's value ("2026-12-11T09:30") as RFC 3339. */
function isoDateTime(s: string): string {
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toISOString();
}

/** What dun says about a question beyond the schema (its request's
 *  _meta.dun; internal/acp/elicit.go askMeta; docs/acp.md "The choice
 *  list"): the options' details and the recommended one, whether
 *  "Something else…" and "Skip" are offered, several picks, the deadline
 *  and what happens at it, who asks, the question's number since the
 *  person's last prompt, and the question's own words. */
export interface AskMeta {
  recommended: string[]; // at most one from dun (_meta.dun.recommended, or an option's recommended)
  details: Record<string, string>; // each option's line of detail, by its value (_meta.dun.options[].detail)
  freeText?: boolean; // offer "Something else…"; undefined: as the schema says (a custom-answer field)
  skip?: boolean; // offer "Skip" (decline); undefined: an agent that does not say (offered)
  multi?: boolean;
  deadline?: number; // ms since the epoch: from timeoutSeconds when sent (no clock skew), else deadline
  onTimeout?: string;
  agent?: string;
  index?: number; // the question's number since the person's last prompt (seq, its older name)
  question?: string;
}

// When each form was first seen (its params object, kept by the store), so
// timeoutSeconds counts from its arrival, not from a tile's remount.
const seenAt = new WeakMap<object, number>();

export function askMetaOf(params: any, now?: number): AskMeta {
  if (now === undefined) {
    now = Date.now();
    if (params && typeof params === "object") {
      if (!seenAt.has(params)) seenAt.set(params, now);
      now = seenAt.get(params)!;
    }
  }
  const m = obj(obj(params?._meta)?.dun) ?? {};
  const opts = (Array.isArray(m.options) ? m.options.map(obj) : []).filter((o: Record<string, any> | undefined): o is Record<string, any> => !!o && typeof o.value === "string");
  const rec = new Set<string>(Array.isArray(m.recommended) ? m.recommended.filter((x: unknown) => typeof x === "string") : []);
  for (const o of opts) if (o.recommended === true) rec.add(o.value);
  const details: Record<string, string> = {};
  for (const o of opts) if (str(o.detail)) details[o.value] = o.detail;
  const secs = num(m.timeoutSeconds);
  const dl = secs !== undefined ? now + secs * 1000 : str(m.deadline) ? Date.parse(m.deadline) : NaN;
  const bool = (v: unknown) => (typeof v === "boolean" ? v : undefined);
  return {
    recommended: [...rec],
    details,
    freeText: bool(m.freeText),
    skip: bool(m.skip),
    multi: bool(m.multi),
    deadline: Number.isFinite(dl) ? dl : undefined,
    onTimeout: str(m.onTimeout),
    agent: str(m.agent),
    index: num(m.index) ?? num(m.seq),
    question: str(m.question),
  };
}

/** Time left as "1:42", "1:02:03", or "0:00" once past. */
export function countdown(ms: number): string {
  const s = Math.max(0, Math.ceil(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${ss}` : `${m}:${ss}`;
}

/** A radio list for a few choices, a select past this many. */
export const RADIO_MAX = 6;

/** A form's outcome as a line for the log: "Red", "Colour: Red · API key:
 *  (secret given)", "declined", … from the gateway's _dunacp/form_done. */
export function outcomeText(schema: any, done: any): string {
  switch (done?.action) {
    case "accept":
      break;
    case "decline":
      return "declined";
    case "cancel":
      return "cancelled";
    case "withdrawn":
      return "no longer asked (answered elsewhere, or the turn ended)";
    case "error":
      return "not answered: " + (str(done.error) || "an error");
    default:
      return String(done?.action ?? "answered");
  }
  const props = obj(obj(schema)?.properties) ?? {};
  const title = (k: string) => str(props[k]?.title) || k;
  const label = (k: string, v: string) => {
    const cs = choicesOf(props[k]?.type === "array" ? props[k]?.items : props[k]);
    return cs?.find((c) => c.value === v)?.label ?? v;
  };
  const parts: [string, string][] = [];
  const content = obj(done.content) ?? {};
  // A custom answer replaces its choice: show the words.
  for (const [k, v] of Object.entries(content)) {
    if (v === "" || v === null || (Array.isArray(v) && v.length === 0)) continue;
    const text = Array.isArray(v) ? v.map((x) => label(k, String(x))).join(", ") : typeof v === "string" ? label(k, v) : String(v);
    parts.push([title(k), text]);
  }
  for (const k of Array.isArray(done.secret) ? done.secret : []) parts.push([title(String(k)), "(secret given)"]);
  if (parts.length === 0) return "answered";
  if (parts.length === 1 && !Array.isArray(done.secret)) return parts[0][1];
  return parts.map(([k, v]) => `${k}: ${v}`).join(" · ");
}
