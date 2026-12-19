// New host, as data (the fresh user's story, docs/dun-acp.md "A window per
// host"; mockup docs/mockups/hosts.html "Add a host"): the steps the
// window walks and where each stands, from what the pairing and the host
// have reported. Pure, so every step's failure is tested.
//
// The order is today's pairing's (relay/flows.ts): the host arrives with
// its name and keys, then the person approves it (the authenticator's
// code; a host of the system checks it), naming it there. The mockup puts
// Approve first; that needs an approval made before the code is shown,
// which the systems wiring brings (docs/relay.md "Every change is
// approved"). The seam is ApproveStep (NewHost.tsx) and its one call,
// Pairing.approve: when approval comes first, it moves up and the rest
// stays.

import { agentsOf, type HostInfo } from "../hosts";
import type { Isolation } from "./hostsec";

/** Where the pairing stands. */
export type Pairing =
  | { phase: "asking" } // a code from the relay
  | { phase: "waiting"; code: string; expires: number } // the line is shown; the machine has not reported
  | { phase: "arrived"; name: string; error?: string } // it reported: approve it (error: the last code was wrong; try again)
  | { phase: "approving"; name: string }
  | { phase: "joined"; name: string }
  | { phase: "failed"; why: FailWhy; error: string; name?: string };

/**
 * Why a pairing failed: expired (the code's time ran out), wrongCode
 * (someone typed a wrong code: it is spent), refused (the person refused,
 * or the machine said no), approval (the authenticator's code was not
 * right, and the pairing is spent), relay (no code, or the relay went
 * away).
 */
export type FailWhy = "expired" | "wrongCode" | "refused" | "approval" | "relay";

export type StepState = "ok" | "now" | "todo" | "bad";

export interface Step {
  id: "run" | "approve" | "folders" | "dun" | "model" | "session";
  title: string;
  state: StepState;
  detail: string;
}

export interface StepInput {
  pairing: Pairing;
  now: number;
  /** The new host's row, once it joined and the desk lists it. */
  host?: HostInfo;
  /** A session the desk holds on it. */
  hasSession: boolean;
  /** The line installs it as a separate user (install.sh --user dun): trust first, the one elevation. */
  separate?: boolean;
  /** Which user it runs as, once its /host said. */
  iso?: Isolation;
}

/** The agent the new host's first session would start with: its dun, else its default. */
function dunOf(h: HostInfo | undefined) {
  const agents = agentsOf(h);
  return agents.find((a) => a.kind === "dun") ?? agents[0];
}

export function newHostSteps(i: StepInput): Step[] {
  const p = i.pairing;
  const joined = p.phase === "joined";
  const name = "name" in p && p.name ? p.name : "the machine";
  const left = p.phase === "waiting" ? Math.max(0, Math.round((p.expires - i.now) / 1000)) : 0;
  const clock = `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;

  // 1. The line, run on the machine: as a separate user, its first step
  // is trust, the one elevation (docs/dun-acp.md "Trust: the one
  // elevation"); every later privileged step is a run you approve.
  let run: Step = { id: "run", title: i.separate ? "Run this on the new machine: it asks for root once" : "Run this on the new machine", state: "now", detail: "" };
  if (p.phase === "asking") run.detail = "Asking the relay for a code…";
  else if (p.phase === "waiting") {
    run = left > 0 ? { ...run, detail: `The code works once. Waiting for the machine… (${clock} left)` } : { ...run, state: "bad", detail: "The code expired before the machine reported. Get a new code and run the new line." };
  } else if (p.phase === "failed" && (p.why === "expired" || p.why === "wrongCode" || p.why === "relay") && !p.name) {
    run = { ...run, state: "bad", detail: p.error };
  } else run = { ...run, state: "ok", title: `Paired: ${name} reported`, detail: "" };

  // 2. Approve, and name it.
  let approve: Step = { id: "approve", title: "Approve and name it", state: "todo", detail: "Adding a host changes your system: the code from your authenticator." };
  if (p.phase === "arrived") approve = { ...approve, state: p.error ? "bad" : "now", detail: p.error || `${name} wants to join. Keep its name or rename it, then approve with your authenticator's code.` };
  else if (p.phase === "approving") approve = { ...approve, state: "now", detail: "Checking the code…" };
  else if (joined) approve = { ...approve, state: "ok", title: `Approved: ${name}`, detail: "" };
  else if (p.phase === "failed" && p.name) approve = { ...approve, state: "bad", detail: p.error };

  // 3. The folders a separate user can reach (granted, each approved).
  let folders: Step = { id: "folders", title: "Its folders", state: "todo", detail: i.separate ? "A separate user reaches only the folders you grant it." : "As your own user it reaches all of yours: less isolated." };
  if (joined && i.iso) {
    const n = i.iso.folders;
    if (!i.iso.separate) folders = { ...folders, state: "ok", title: `Runs as ${i.iso.user}, your own user`, detail: "Less isolated: its agents reach everything your account can." };
    else if (n === 0) folders = { ...folders, state: "now", title: `Runs as ${i.iso.user}`, detail: "It reaches only its own home. Grant it a folder of yours: root does it, once you approve." };
    else folders = { ...folders, state: "ok", title: `Runs as ${i.iso.user}: ${n === 1 ? "1 folder" : `${n} folders`}`, detail: "" };
  } else if (joined) folders = { ...folders, state: "now", detail: `Asking ${name} which user it runs as…` };

  // 4. dun on it: found, or installed.
  const dun = dunOf(i.host);
  let dunStep: Step = { id: "dun", title: "dun on it", state: "todo", detail: "Found on it, or installed from its signed release." };
  if (joined) {
    const h = i.host;
    if (!h || !h.reachable) dunStep = { ...dunStep, state: "now", detail: `Waiting for ${name} to answer through the system…` };
    else if (h.install?.state === "running") dunStep = { ...dunStep, state: "now", detail: "Installing dun…" };
    else if (dun) dunStep = { ...dunStep, state: "ok", title: `${dun.label || dun.name} found`, detail: "" };
    else if (h.install?.state === "failed") dunStep = { ...dunStep, state: "bad", detail: `The install failed: ${h.install.error || "no reason given"}. Try again, or install dun on ${name} by hand.` };
    else if ((h.agentSetup?.install ?? []).includes("dun")) dunStep = { ...dunStep, state: "now", detail: `No dun on ${name}. Install it: dun-acp fetches dun's signed release and checks it there.` };
    else dunStep = { ...dunStep, state: "bad", detail: `No dun on ${name}, and its dun-acp cannot install one. Install dun there, then look again.` };
  }

  // 5. A model.
  let model: Step = { id: "model", title: "A model", state: "todo", detail: "One found on it (a local server), or paste a key, which stays on that machine." };
  if (dunStep.state === "ok" && dun) {
    if (dun.dun?.setup && !dun.dun.configured) model = { ...model, state: "now", detail: `dun has no model on ${name}: nothing here works until it has one. ${model.detail}` };
    else model = { ...model, state: "ok", title: dun.dun?.model ? `Model: ${dun.dun.model}` : "A model is set", detail: "" };
  }

  // 6. The first session.
  let session: Step = { id: "session", title: "First session", state: "todo", detail: "Pick a folder on it; the session opens." };
  if (model.state === "ok") session = i.hasSession ? { ...session, state: "ok", title: "A session is open", detail: "" } : { ...session, state: "now" };
  return [run, approve, folders, dunStep, model, session];
}

/** The pairing failure's words, by why. */
export function failWords(why: FailWhy, error = ""): string {
  switch (why) {
    case "expired":
      return "The code expired before the machine reported. Get a new code and run the new line.";
    case "wrongCode":
      return "Someone tried a wrong code, so this code is now spent. If that was not you, someone is guessing.";
    case "refused":
      return error || "The pairing was refused.";
    case "approval":
      return `${error || "The authenticator's code was not right"}. This pairing is spent: get a new code, run the new line, and type the code the authenticator shows then.`;
    case "relay":
      return `The relay: ${error || "no answer"}. Check the connection, then get a new code.`;
  }
}

/** A host's name as the desk can use it: letters, digits, '.', '_' and '-'. */
export function hostNameOK(n: string): boolean {
  return /^[A-Za-z0-9._-]{1,64}$/.test(n);
}

/** The separate user's name the setup recommends. */
export const SEPARATE_USER = "dun";

/** The install line, and the parts "Download and check it first" names; user: as that separate user. */
export function pairLine(origin: string, code: string, user = ""): string {
  return `curl -fsSL ${origin}/install.sh | sh -s -- --pair ${code} --relay ${origin}${user ? ` --user ${user}` : ""}`;
}

/**
 * The line moves a host that is already paired and runs as its person to
 * the separate user, in place: no pairing code (the host keeps its
 * pairing, its name and its label), and the gateway home to move: the
 * person's DUN_ACP_HOME where the machine sets it, the default folder
 * where it does not, written the way the shell expands it, since the
 * desk cannot see the machine's environment. install.sh downloads the
 * release (with trust) and the one elevation — trust-setup.sh
 * --move-home — moves the home to the user's home, chowns it, and pairs
 * nothing.
 */
export function moveLine(origin: string, user = SEPARATE_USER): string {
  return `curl -fsSL ${origin}/install.sh | sh -s -- --relay ${origin} --user ${user} --move-home \${DUN_ACP_HOME:-\$HOME/.config/dun-acp}`;
}
