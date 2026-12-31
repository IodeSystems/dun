// The hostless app's screens (docs/relay.md "The app, hostless, and adding
// hosts"): the first visit (create a system with its authenticator, or join
// one with a code), and the dialogs that add a host or a device by a code.
// Buttons: the primary action on the right, refusing or going back on the
// left (Carl's rule).

import { useEffect, useRef, useState } from "react";
import { renderSVG } from "uqr";
import * as store from "../store";
import * as app from "./app";
import { createSystem, GAVE_UP, issuerPending, joinAsDevice, JoinState, type Pending } from "./flows";
import { Approve } from "./Approve";
import { passkeysHere, passkeyWords } from "./passkey";
import { SysError } from "./syscalls";
import { systemColour } from "../shell/origin";
import { joinLink, relayOf, sameRelay, systemAt } from "../shell/systems";
import { fromB64, fromB64url } from "./bytes";
import { claim, issue, sendSlot, WrongCodeError, type Issued } from "./pair";
import { parseSlotLink } from "../shell/slot";
import { cameraWords, startScan } from "./scan";
import { checkInvite, redeem, type Admission as AdmissionInfo, type RelayUser } from "./admit";
import { base32, checkTOTP, fromBase32, keyPrint, otpauthURI, parseCode, relaySystemID } from "./system";
import { unstableOf, releaseLabel } from "../version";
import { PathDialog } from "./path";
import { CommandBlock, openHost } from "./hoststatus";
import { repairLines } from "./status";
import { KeyboardSettings } from "../keymap/KeysUI";
import { SideBarSettings } from "../nav/SideBarSettings";
import { ScriptSettings } from "../browser/ScriptSettings";
import { SubAgentsSettings } from "../agents/SubAgentsSettings";
import { NotifySettings } from "../nav/NotifySettings";
import "./relay.css";
import "../tiles/hostwin.css";
import { sendErrors, setSendErrors } from "../debug/reports";

/** The app's own release, or "development build" (docs/relay.md "Updating"). */
function AppRelease() {
  const version = app.useHostless((s) => s.version);
  const release = app.useHostless((s) => s.release);
  const latest = app.useHostless((s) => s.latest);
  if (release && version) {
    const state = latest ? appUpdateWords(version, latest) : "";
    return (
      <span title="This app is a signed dun release">
        {releaseLabel(version, true)}
        {state && <span className="muted"> · {state}</span>}
      </span>
    );
  }
  return (
    <span className="devBuild" title={unstableOf(version) ? "Unstable: CI's build of dev, unsigned (the unstable channel); this app's code is not covered by dun's release signature" : "Not a signed release: this app's code is not covered by dun's release signature"}>
      {version ? releaseLabel(version, false) : "development build"}
    </span>
  );
}

/** The app against the newest release: its operator's update timer installs it. */
function appUpdateWords(version: string, latest: string): string {
  if (version === latest) return "the newest release";
  return cmpVersion(latest, version) > 0 ? `update available: ${latest} (the operator's update timer installs it)` : `newer than the release (${latest})`;
}

function cmpVersion(a: string, b: string): number {
  const p = (v: string) => v.replace(/^v/, "").split(/[-+]/)[0].split(".").map((n) => parseInt(n, 10) || 0);
  const [x, y] = [p(a), p(b)];
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] - y[i];
  return 0;
}

function guessDeviceName(): string {
  const ua = navigator.userAgent;
  const browser = /Firefox\//.test(ua) ? "Firefox" : /Edg\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Browser";
  const os = /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Mac OS X/.test(ua) ? "Mac" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : "";
  return os ? `${browser} on ${os}` : browser;
}

/** The relay's public address: what it says it is, else this page's origin. */
export function relayURL(): string {
  return app.get().publicURL || location.origin;
}

function Buttons({ children }: { children: React.ReactNode }) {
  return <div className="sysButtons">{children}</div>;
}

/**
 * The first visit: no system in this browser yet (the fresh user's story,
 * docs/dun-acp.md "A window per host"; mockup docs/mockups/hosts.html
 * "Welcome"). Three steps: make the system (this browser's key and the
 * authenticator), add the first host (the New host window opens next),
 * a model and the first session there.
 */
/**
 * A locked system (docs/relay.md "Locked until unlocked"): its name and
 * the unlock, nothing else. The passkey when this device has one, else
 * (or instead) the authenticator's code. No tunnel opens before it.
 */
export function Locked() {
  const lock = app.useHostless((s) => s.lock);
  const label = app.useHostless((s) => s.relaySys);
  const [code, setCode] = useState("");
  const [useCode, setUseCode] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const passkey = lock.passkey && passkeysHere() && !useCode;
  const busy = lock.state === "unlocking";
  const go = async (how: "passkey" | { totp: string }) => {
    setErr(null);
    try {
      await app.unlock(how);
    } catch (e) {
      if (e instanceof SysError && e.status === 401) setErr(how === "passkey" ? "That passkey is not this system's." : "That code is not right. Check the authenticator's clock, and type the code it shows now.");
      else if (e instanceof SysError && e.status === 429) setErr("Too many tries: wait a minute, then try again.");
      else if (how === "passkey") setErr(passkeyWords(e));
      else setErr(e instanceof Error ? e.message : String(e));
    }
  };
  const apex = location.host.slice(location.hostname.indexOf(".") + 1);
  return (
    <div className="center sysPage">
      <form
        className="sysCard locked"
        role="main"
        aria-label={`Unlock ${lock.name}`}
        onSubmit={(e) => {
          e.preventDefault();
          if (passkey) void go("passkey");
          else if (code.replace(/\s/g, "").length === 6) void go({ totp: code.replace(/\s/g, "") });
        }}
      >
        <h2>
          <span className="sysDot" style={{ background: systemColour(label) }} aria-hidden /> {lock.name || "A system"}
        </h2>
        <p className="small">Locked. {passkey ? "Unlock it with this device's passkey." : "Unlock it with the authenticator's code."}</p>
        {!passkey && (
          <>
            <label className="sr" htmlFor="unlockCode">
              The authenticator's code
            </label>
            <input id="unlockCode" className="mono" inputMode="numeric" autoComplete="one-time-code" placeholder="6 digits" value={code} onChange={(e) => setCode(e.target.value)} maxLength={8} autoFocus disabled={busy} />
          </>
        )}
        {(err || lock.why) && <p className="err">{err || lock.why}</p>}
        <div className="sysButtons">
          {lock.passkey && passkeysHere() ? (
            <button type="button" className="linkish" onClick={() => (setUseCode(!useCode), setErr(null))} disabled={busy}>
              {useCode ? "Use the passkey" : "Use the code instead"}
            </button>
          ) : (
            <span />
          )}
          <button className="primary" type="submit" disabled={busy || (!passkey && code.replace(/\s/g, "").length !== 6)} autoFocus={passkey}>
            {busy ? "Unlocking…" : "Unlock"}
          </button>
        </div>
        {apex.includes(".") || apex.startsWith("localhost") ? (
          <p className="hwNote">
            <a href={`${location.protocol}//${apex}/`}>Your other systems</a>
          </p>
        ) : null}
      </form>
    </div>
  );
}

export function Onboard() {
  const label = app.useHostless((s) => s.label);
  const create = app.useHostless((s) => s.create);
  if (label && !create) return <JoinHere />;
  return (
    <div className="center sysPage">
      <div className="sysCard hw" role="main">
        <div className="hwHead">
          <h3>Welcome</h3>
          <span className="hwM">your agents, on your machines, from any browser</span>
        </div>
        <div className="nhStep now" data-step="system">
          <span className="nhN" aria-hidden>
            1
          </span>
          <div className="nhT">
            <b>Make your system</b>
            <div className="nhD">This browser gets its own key (it never leaves it). Scan the code into an authenticator: every change to your system (a host, a device) asks for it.</div>
            <MakeSystem />
          </div>
          <span />
        </div>
        <div className="nhStep todo">
          <span className="nhN" aria-hidden>
            2
          </span>
          <div className="nhT">
            <b>Add your first host</b>
            <div className="nhD">The machine your agents run on: this laptop, a desktop, a server.</div>
          </div>
          <span />
        </div>
        <div className="nhStep todo">
          <span className="nhN" aria-hidden>
            3
          </span>
          <div className="nhT">
            <b>A model, then your first session</b>
          </div>
          <span />
        </div>
        <p className="hwNote">Already ran dun-acp on this machine? Open http://localhost:7477 instead: it is a host already, and starts at step 3.</p>
      </div>
    </div>
  );
}

/**
 * A system's own address with no system in this browser, and no new one
 * to make: it can only be joined (its id is fixed by the address). The
 * landing page (the apex) makes new ones.
 */
function JoinHere() {
  const [sent] = useState(() => !!app.get().join); // as the page came: the link's code, taken from the address
  const apex = location.host.slice(location.hostname.indexOf(".") + 1);
  return (
    <div className="center sysPage">
      <div className="sysCard hw" role="main">
        <div className="hwHead">
          <h3>Join this system</h3>
          <span className="hwM">{location.host}</span>
        </div>
        {!sent && <p className="small">This is a system's own address. On a device already in it, choose Add a device: it shows a code to type here.</p>}
        <MakeSystem joinOnly />
        <p className="hwNote">
          A new system instead? Make one at <a href={`${location.protocol}//${apex}/`}>{apex}</a>: each gets its own address.
        </p>
      </div>
    </div>
  );
}

/**
 * Step 1, Make your system: the seam for the systems wiring (docs/relay.md
 * "Several systems": one origin per system, passkeys, the lock). Today:
 * create (a name, this device's name, an invite on an invite-only relay),
 * the authenticator's QR and its code; or join with a code from a device
 * already in. One component; its one call at the end is app.adopt.
 */
function MakeSystem({ joinOnly = false }: { joinOnly?: boolean }) {
  const create = app.useHostless((s) => s.create);
  const label = app.useHostless((s) => s.label);
  const [step, setStep] = useState<"choose" | "name" | "totp" | "join">(joinOnly ? "join" : create ? "name" : "choose");
  const [sysName, setSysName] = useState(create?.name || "Personal");
  const [devName, setDevName] = useState(guessDeviceName);
  const [made, setMade] = useState<Awaited<ReturnType<typeof createSystem>> | null>(null);
  // A code the address brought (#join=, taken at once by main.tsx): filled in, used once; from the QR (scan), joined at once.
  const [sent] = useState(() => app.get().join);
  const [code, setCode] = useState(joinOnly ? (sent?.code ?? "") : "");
  const [myKey, setMyKey] = useState("");
  const [myNumber, setMyNumber] = useState(""); // the join number (a reverse join: Show a code), once the other device sent its key
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState("");
  const extractable = app.useHostless((s) => s.extractable);
  const inviteOnly = app.useHostless((s) => s.invite);
  const [invite, setInvite] = useState("");
  // The invite names no user: the person gives their email and name.
  const [needWho, setNeedWho] = useState(false);
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");

  const make = async () => {
    setErr(null);
    if (inviteOnly) {
      // Checked now, spent when the system is made (after the authenticator).
      setBusy("Checking the invite…");
      try {
        const c = await checkInvite(relayURL(), invite, needWho ? { email, name } : undefined);
        if (!c.user && !needWho) return setNeedWho(true);
      } catch (e) {
        return setErr(e instanceof Error ? e.message : String(e));
      } finally {
        setBusy("");
      }
    }
    const keys = await app.deviceKeys();
    setMade(await createSystem(sysName.trim(), devName.trim(), keys, relayURL(), create ? fromB64url(create.id) : undefined));
    setStep("totp");
  };
  const finish = async () => {
    if (!made) return;
    setErr(null);
    if (!(await checkTOTP(made.secret, code))) return setErr("That code is not right. Check the authenticator's clock, and type the code it shows now.");
    if (inviteOnly) {
      try {
        setBusy("Redeeming the invite…");
        const keys = await app.deviceKeys();
        await redeem(relayURL(), invite, await relaySystemID(made.sys.id), keys.sign, [], needWho ? { email, name } : undefined);
      } catch (e) {
        return setErr(e instanceof Error ? e.message : String(e));
      } finally {
        setBusy("");
      }
    }
    await app.adopt(made.sys, true, "fresh");
    app.setCreate(null);
    made.secret.fill(0);
    await store.afterSystem();
    store.openNewHost(); // step 2: the New host window
  };
  // The join in flight: its JoinState (its pairing channel once claimed; Cancel, or the other device approving it).
  const pairing = useRef<{ js: JoinState } | null>(null);
  const [approving, setApproving] = useState(false);
  const join = async () => {
    const c = parseCode(code);
    if (!c) return setErr("A code is a number and three words, e.g. 7-guitar-orbit-velvet.");
    setErr(null);
    app.setJoin(null);
    const run = { js: new JoinState() };
    run.js.changed = (s) => pairing.current === run && setApproving(s === "approving");
    run.js.numbered = (n) => pairing.current === run && setMyNumber(n);
    const number = !!sent?.number && joinOnly;
    pairing.current = run;
    try {
      setBusy("Connecting…");
      const ch = await claim(relayURL(), c);
      run.js.ch = ch;
      if (run.js.state === "cancelled") return ch.close();
      const keys = await app.deviceKeys();
      setMyKey(await keyPrint(keys.sign.pub));
      setBusy("Waiting for the other device to approve.");
      const sys = await joinAsDevice(ch, keys, devName.trim(), label || undefined, run.js, number);
      await app.adopt(sys, true, "fresh");
      await store.afterSystem();
    } catch (e) {
      if (run.js.state !== "cancelled") setErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (pairing.current === run) {
        pairing.current = null;
        setBusy("");
        setMyKey("");
        setMyNumber("");
        setApproving(false);
      }
    }
  };
  // Cancel while it waits: the other device is told, the channel closed, the form back.
  // Refused (JoinState) once the other device is sending its approval: Cancel is not shown then.
  const cancelJoin = () => {
    const run = pairing.current;
    if (!run || !run.js.cancel()) return;
    pairing.current = null;
    setBusy("");
    setMyKey("");
    setMyNumber("");
    setApproving(false);
  };
  // Scanned (the QR's link): the join starts at once, no Join press (docs/relay.md "Joining a device: who sends what").
  const scanned = useRef(joinOnly && !!sent?.scan);
  useEffect(() => {
    if (!scanned.current) return;
    scanned.current = false;
    void join();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="sysMake">
      {step === "choose" && (
          <>
            <p>This app reaches your hosts through an end-to-end encrypted relay: it carries only ciphertext, and keeps no keys.</p>
            <p className="muted small">A system is your devices and hosts. Create one on your first device; join it from the others with a code.</p>
            {inviteOnly && (
              <p className="small sysNote" role="note">
                This relay is invite-only. To create a system here, ask its operator for an invite, or run your own relay (<span className="mono">dun-acp serve --hostless</span>). Joining a system that is already here needs only a code from one of its devices.
              </p>
            )}
            <Buttons>
              <button onClick={() => setStep("join")}>Join with a code</button>
              <button className="primary" onClick={() => setStep("name")} autoFocus>
                Create a system
              </button>
            </Buttons>
          </>
        )}
        {step === "name" && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void make();
            }}
          >
            <label htmlFor="sysName">The system's name</label>
            <input id="sysName" value={sysName} onChange={(e) => setSysName(e.target.value)} maxLength={64} autoFocus />
            <label htmlFor="devName">This device's name</label>
            <input id="devName" value={devName} onChange={(e) => setDevName(e.target.value)} maxLength={64} />
            {inviteOnly && (
              <>
                <label htmlFor="invite">Invite code</label>
                <textarea id="invite" className="mono sysInvite" rows={3} value={invite} onChange={(e) => setInvite(e.target.value)} placeholder="The invite the relay's operator gave you" autoCapitalize="none" autoComplete="off" spellCheck={false} />
                <p className="muted small">This relay is invite-only: an invite admits one system, and every host and device you add to it after.</p>
                {needWho && <WhoFields email={email} setEmail={setEmail} name={name} setName={setName} />}
              </>
            )}
            {busy && (
              <p className="muted small" role="status">
                {busy}
              </p>
            )}
            {err && <p className="err">{err}</p>}
            <Buttons>
              <button type="button" onClick={() => (create ? history.back() : setStep("choose"))}>
                Back
              </button>
              <button className="primary" type="submit" disabled={!sysName.trim() || !devName.trim() || (inviteOnly && !invite.trim()) || (needWho && (!email.trim() || !name.trim())) || !!busy}>
                Next
              </button>
            </Buttons>
          </form>
        )}
        {step === "totp" && made && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void finish();
            }}
          >
            <h2>Set up the authenticator</h2>
            <p className="small">
              Every change to the system (a new host, a new device) needs a code from an authenticator app as well as this device. Scan this once; it is not shown again. Keep the authenticator somewhere other than this device if you can.
            </p>
            <div className="sysQR" aria-label="The authenticator's QR code" dangerouslySetInnerHTML={{ __html: renderSVG(otpauthURI(made.sys.name, made.secret), { ecc: "M", border: 2 }) }} />
            <details className="small">
              <summary>Can't scan it?</summary>
              <p>
                Type this key: <code className="mono sysSecret">{base32(made.secret).replace(/(.{4})/g, "$1 ").trim()}</code>
              </p>
            </details>
            <label htmlFor="totp">The code the authenticator shows</label>
            <input id="totp" className="mono" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} maxLength={8} autoFocus />
            {busy && (
              <p className="muted small" role="status">
                {busy}
              </p>
            )}
            {err && <p className="err">{err}</p>}
            <Buttons>
              <button
                type="button"
                onClick={() => {
                  setErr(null);
                  setStep("name");
                }}
              >
                Back
              </button>
              <button className="primary" type="submit" disabled={code.replace(/\s/g, "").length !== 6 || !!busy}>
                Create the system
              </button>
            </Buttons>
          </form>
        )}
        {step === "join" && busy && (
          <div className="sysJoinWait">
            <p role="status">{approving ? "The other device is approving." : busy}</p>
            {myNumber && (
              <p className="sysNumberShown" aria-label="The number to type on the other device">
                <span className="small">Type this number on the other device:</span> <span className="mono">{myNumber}</span>
              </p>
            )}
            {myKey && !(sent?.number && joinOnly) && (
              <p className="small">
                It shows this device's key: <span className="mono">{myKey}</span>. If it doesn't, don't approve.
              </p>
            )}
            <p className="muted small">This device: {devName.trim()}. You can rename it in Devices later.</p>
            {!approving && (
              <Buttons>
                <button type="button" className="linkish" onClick={cancelJoin}>
                  Cancel
                </button>
              </Buttons>
            )}
          </div>
        )}
        {step === "join" && !busy && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void join();
            }}
          >
            <p className="small">{joinOnly && sent ? "The code came with the link. The device already in the system asks you to approve this one." : "On a device already in the system, choose Add a device: it shows a code. Type it here."}</p>
            <label htmlFor="joinCode">The code</label>
            <input id="joinCode" className="mono" placeholder="7-guitar-orbit-velvet" value={code} onChange={(e) => setCode(e.target.value)} autoFocus={!(joinOnly && sent)} autoCapitalize="none" autoComplete="off" spellCheck={false} />
            <label htmlFor="devName2">This device's name</label>
            <input id="devName2" value={devName} onChange={(e) => setDevName(e.target.value)} maxLength={64} />
            {err && <p className="err">{err}</p>}
            <Buttons>
              {!joinOnly && (
                <button type="button" onClick={() => setStep("choose")}>
                  Back
                </button>
              )}
              <button className="primary" type="submit" disabled={!code.trim() || !devName.trim()} autoFocus={joinOnly && !!sent}>
                Join
              </button>
            </Buttons>
          </form>
        )}
        {extractable && <p className="muted small">This browser's WebCrypto lacks Ed25519 or X25519, so this device's keys are kept in a form the page can read.</p>}
    </div>
  );
}

/**
 * Add a device's way in: one link (the system's own address with the code
 * in the fragment, which no server sees), its QR (marked scan=1: it joins
 * without the Join press), and the address and the code apart for typing. The same on every page: the system's address
 * comes from its label and its relay (systemAt), not from this page's. The
 * code works once, briefly, and the person approves the device here when
 * it arrives.
 */
export function DeviceLink({ code }: { code: string }) {
  const label = app.useHostless((s) => s.relaySys);
  const relay = app.useHostless((s) => s.sys?.relay ?? "");
  const origin = systemAt(label, relay);
  const link = origin ? joinLink(origin, code) : "";
  const scan = origin ? joinLink(origin, code, true) : ""; // the QR's: joins at once
  const [copied, setCopied] = useState(false);
  if (!link)
    return (
      <>
        <p className="small">{label ? `This system's relay is at an IP address (${relay}), so the system has no address of its own and there is no link.` : "This page has not opened its system yet, so there is no link."} On the new device, open this address:</p>
        <p className="sysPlain mono" aria-label="The address to open">
          {relay || location.origin}
        </p>
        <p className="small">then choose Join with a code, and type:</p>
        <p className="sysPlain mono" aria-label="The code">
          {code}
        </p>
      </>
    );
  return (
    <>
      <p className="small">On the new device, open this link, or scan it:</p>
      <p className="sysPlain mono" aria-label="The link to open">
        {link}
      </p>
      <Buttons>
        <button
          onClick={() =>
            void navigator.clipboard?.writeText(link).then(
              () => setCopied(true),
              () => store.toast("Copy failed: select the link and copy it"),
            )
          }
        >
          {copied ? "Copied" : "Copy the link"}
        </button>
      </Buttons>
      <div className="sysQR" aria-label="The link's QR code" dangerouslySetInnerHTML={{ __html: renderSVG(scan, { ecc: "M", border: 2 }) }} />
      <p className="small">Or open the address and type the code:</p>
      <p className="sysPlain mono" aria-label="The address to open">
        {origin}
      </p>
      <p className="sysPlain mono" aria-label="The code">
        {code}
      </p>
    </>
  );
}

/**
 * Scan its code (docs/relay.md "Either side shows the code", reverse step
 * 3): the camera, until a new device's code is in view. onLink gets each
 * code read; it says whether to stop.
 */
function ScanCode({ onLink }: { onLink: (text: string) => boolean }) {
  const video = useRef<HTMLVideoElement>(null);
  const [err, setErr] = useState<string | null>(null);
  const take = useRef(onLink);
  take.current = onLink;
  useEffect(() => {
    let stop: (() => void) | null = null;
    let live = true;
    void startScan(video.current!, (t) => take.current(t)).then(
      (f) => (live ? (stop = f) : f()),
      (e) => live && setErr(cameraWords(e)),
    );
    return () => {
      live = false;
      stop?.();
    };
  }, []);
  return (
    <>
      <p className="small">Point this device's camera at the code the new device shows.</p>
      <video ref={video} className="sysScan" aria-label="The camera" playsInline muted />
      {err && <p className="err">{err}</p>}
    </>
  );
}

/** The hostless app's dialogs over the desk. */
export function Dialogs() {
  const d = app.useHostless((s) => s.dialog);
  if (!d) return null;
  const close = () => app.openDialog(null);
  return (
    <div className="scrim" onMouseDown={close}>
      <div className="sysDialog" role="dialog" aria-label={d.kind === "addHost" ? "Add a host" : d.kind === "addDevice" ? "Add a device" : d.kind === "path" ? "The connection to a host" : "The system"} onMouseDown={(e) => e.stopPropagation()}>
        {d.kind === "system" ? <SystemInfo close={close} redeem={d.redeem} /> : d.kind === "path" ? <PathDialog mailbox={d.mailbox} close={close} /> : <AddByCode kind={d.kind === "addHost" ? "host" : "device"} replaces={d.kind === "addHost" ? d.replaces : undefined} close={close} />}
      </div>
    </div>
  );
}

/** The person's email and name, for an invite that names no user. */
function WhoFields({ email, setEmail, name, setName }: { email: string; setEmail: (s: string) => void; name: string; setName: (s: string) => void }) {
  return (
    <>
      <p className="small">This invite doesn't name you: give your email and name. The relay keeps them for its operator (and for bug reports you send); it mails a code to confirm the email.</p>
      <label htmlFor="whoEmail">Your email</label>
      <input id="whoEmail" type="email" value={email} onChange={(e) => setEmail(e.target.value)} maxLength={254} autoComplete="email" autoCapitalize="none" spellCheck={false} />
      <label htmlFor="whoName">Your name</label>
      <input id="whoName" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} autoComplete="name" />
    </>
  );
}

/** Who the relay says the system belongs to: the operator's word (an invite or a statement they signed), or what its owner gave. */
export function SignedInAs({ user }: { user: RelayUser }) {
  const who = user.name || user.email || user.id;
  return (
    <p className="small sysUser" title={"The relay's record of who this system belongs to: what its operator stated (an invite or a statement they signed), or what you gave when you redeemed the invite. User " + user.id}>
      Signed in as <strong>{who}</strong>
      {user.name && user.email ? <> ({user.email})</> : null}
      {user.email && !user.emailVerified ? <span className="muted"> · email not confirmed</span> : null}
      <span className="muted"> · as this relay records it</span>
    </p>
  );
}

/** Confirming the user's email: a code mailed to it. It gates nothing: the invite was the approval. */
function ConfirmEmail({ adm }: { adm: AdmissionInfo }) {
  const u = adm.user;
  const pending = adm.pending;
  const [code, setCode] = useState("");
  const [change, setChange] = useState(false);
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  if (!adm.member || (!pending && (!u?.email || u.emailVerified) && !change)) {
    return u?.emailVerified ? (
      <Buttons>
        <button onClick={() => setChange(true)}>Change email</button>
      </Buttons>
    ) : null;
  }
  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setErr(null);
    try {
      await f();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  if (!adm.mail) return <p className="muted small">This relay can't send email yet: your email stays unconfirmed until it can.</p>;
  if (change || !pending) {
    return (
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            await app.sendEmailCode(change ? email.trim() : "");
            setChange(false);
          });
        }}
      >
        {change ? (
          <>
            <label htmlFor="newEmail">New email</label>
            <input id="newEmail" type="email" value={email} onChange={(e) => setEmail(e.target.value)} maxLength={254} autoComplete="email" autoCapitalize="none" spellCheck={false} autoFocus />
            <p className="muted small">The relay mails a code to it; your email changes when you confirm it.</p>
          </>
        ) : (
          <p className="small">Confirm your email: the relay mails a code to {u?.email}.</p>
        )}
        {err && <p className="err">{err}</p>}
        <Buttons>
          {change && (
            <button type="button" onClick={() => setChange(false)} disabled={busy}>
              Cancel
            </button>
          )}
          <button className="primary" type="submit" disabled={busy || (change && !email.trim())}>
            {busy ? "Sending…" : "Send a code"}
          </button>
        </Buttons>
      </form>
    );
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void run(() => app.confirmEmailCode(code));
      }}
    >
      <label htmlFor="emailCode">The code mailed to {pending.email}</label>
      <input id="emailCode" className="mono" value={code} onChange={(e) => setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={6} />
      {err && <p className="err">{err}</p>}
      <Buttons>
        <button type="button" onClick={() => void run(() => app.sendEmailCode())} disabled={busy}>
          Send another
        </button>
        <button className="primary" type="submit" disabled={busy || code.trim().length !== 6}>
          Confirm
        </button>
      </Buttons>
    </form>
  );
}

/**
 * An invite-only relay's view of the system, and redeeming an invite for
 * it (an existing system the relay does not admit yet). The way in is never
 * hidden: when the relay's answer did not come (admissionError), it says
 * why and still offers to redeem; the redemption itself says whether one
 * is needed.
 */
export function Admission({ startOpen = false }: { startOpen?: boolean }) {
  const adm = app.useHostless((s) => s.admission);
  const admErr = app.useHostless((s) => s.admissionError);
  const inviteOnly = app.useHostless((s) => s.invite);
  const relaySys = app.useHostless((s) => s.relaySys);
  const [open, setOpen] = useState(startOpen);
  const [invite, setInvite] = useState("");
  const [needWho, setNeedWho] = useState(false);
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [checking, setChecking] = useState(false);
  useEffect(() => {
    void app.refreshAdmission();
  }, []);
  const unknown = !adm && (!!admErr || inviteOnly);
  if (!adm?.invite && !unknown && !open) return null;
  const go = async () => {
    setBusy(true);
    setErr(null);
    try {
      const who = needWho ? { email, name } : undefined;
      const c = await checkInvite(relayURL(), invite, who);
      if (!c.user && !needWho) return setNeedWho(true);
      await app.redeemInvite(invite, who);
      setDone(true);
      setOpen(false);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const form = open && (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void go();
      }}
    >
      <label htmlFor="redeemInvite">Invite code</label>
      <textarea id="redeemInvite" className="mono sysInvite" rows={3} value={invite} onChange={(e) => setInvite(e.target.value)} autoFocus autoCapitalize="none" autoComplete="off" spellCheck={false} />
      <p className="muted small">It admits this system with every host and device it has now.</p>
      {needWho && <WhoFields email={email} setEmail={setEmail} name={name} setName={setName} />}
      {err && <p className="err">{err}</p>}
      <Buttons>
        <button type="button" onClick={() => setOpen(false)} disabled={busy}>
          Cancel
        </button>
        <button className="primary" type="submit" disabled={busy || !invite.trim() || (needWho && (!email.trim() || !name.trim()))}>
          {busy ? "Redeeming…" : "Redeem"}
        </button>
      </Buttons>
    </form>
  );
  if (!adm)
    return (
      <div className="sysAdmission">
        <p className="small" role="status">
          {admErr ? (
            <span className="err">The relay did not say whether it admits this system ({admErr}).</span>
          ) : (
            <span className="muted">Asking the relay whether it admits this system…</span>
          )}{" "}
          <span className="muted">If it is not admitted, redeem an invite from the relay's operator; redeeming says whether one is needed. Its id on the relay: </span>
          <span className="mono sysRelayID">{relaySys}</span>
        </p>
        {!open && (
          <Buttons>
            <button
              disabled={checking}
              onClick={() => {
                setChecking(true);
                void app.refreshAdmission().finally(() => setChecking(false));
              }}
            >
              {checking ? "Asking…" : "Ask again"}
            </button>
            <button className="primary" onClick={() => setOpen(true)}>
              Redeem an invite
            </button>
          </Buttons>
        )}
        {form}
      </div>
    );
  return (
    <div className="sysAdmission">
      {adm.admitted && adm.user && <SignedInAs user={adm.user} />}
      {adm.admitted && <ConfirmEmail adm={adm} />}
      <p className="small muted">
        {adm.admitted ? (
          <>The relay is invite-only; this system is admitted{done ? ": its hosts reconnect within half a minute" : ""}.</>
        ) : adm.revoked ? (
          <span className="err">This system was removed from this relay: its hosts and devices cannot use it, and it cannot be admitted again. Forget deletes it and this device's keys from this browser and goes back to the app's page.</span>
        ) : (
          <span className="err">This relay is invite-only, and this system is not admitted: its hosts and devices cannot use it until you redeem an invite from the relay's operator.</span>
        )}{" "}
        Its id on the relay: <span className="mono sysRelayID">{relaySys}</span>
      </p>
      {!adm.admitted && !adm.revoked && !open && (
        <Buttons>
          <button className="primary" onClick={() => setOpen(true)}>
            Redeem an invite
          </button>
        </Buttons>
      )}
      {!adm.admitted && !adm.revoked && form}
      {adm.revoked && <ForgetRemoved />}
    </div>
  );
}

/** Forget, for a system its relay removed: no way back on this relay, so the page starts over. */
function ForgetRemoved() {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  return (
    <>
      {err && <p className="err">{err}</p>}
      <Buttons>
        <button
          className="primary danger"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            setErr(null);
            app.forgetHere().catch((e) => {
              setErr(String((e as Error).message || e));
              setBusy(false);
            });
          }}
        >
          {busy ? "Forgetting…" : "Forget"}
        </button>
      </Buttons>
    </>
  );
}

/** Uncaught errors to the app's tracker, where its operator set one up (debug/reports.ts); on unless turned off here. */
function SendErrors() {
  const [on, setOn] = useState(sendErrors);
  return (
    <label className="small sysSend" title="Only where the app's operator set up a tracker; otherwise errors stay in the debug panel (Ctrl K: Debug panel)">
      <input
        type="checkbox"
        checked={on}
        onChange={(e) => {
          setSendErrors(e.target.checked);
          setOn(e.target.checked);
        }}
      />{" "}
      Send this app's errors to its issue tracker
    </label>
  );
}

function SystemInfo({ close, redeem }: { close: () => void; redeem?: boolean }) {
  const sys = app.useHostless((s) => s.sys);
  return (
    <>
      <h2>{sys?.name}</h2>
      <p className="small muted">
        This device: {sys?.deviceName}. Relay: <span className="mono">{sys?.relay}</span>
      </p>
      <p className="small muted">
        App: <AppRelease />
      </p>
      <p className="small muted">
        This desk is served by <span className="mono">{location.host}</span>.{" "}
        <a href="https://github.com/IodeSystems/dun/blob/dev/docs/security.md" target="_blank" rel="noreferrer">
          What that means for security
        </a>
      </p>
      <Admission startOpen={redeem} />
      <SendErrors />
      <p className="small">
        <button
          className="linkish"
          onClick={() => {
            close();
            store.openDevices();
          }}
        >
          Devices and hosts, the lock, History, Prove isolation…
        </button>
      </p>
      <KeyboardSettings />
      <SideBarSettings />
      <NotifySettings />
      <ScriptSettings />
      <SubAgentsSettings />
      <Buttons>
        <button onClick={() => app.dropAll()} title="Drop every connection to the hosts; sessions resume on the new ones">
          Reconnect
        </button>
        <button className="primary" onClick={close}>
          Done
        </button>
      </Buttons>
    </>
  );
}

function AddByCode({ kind, close, replaces }: { kind: "host" | "device"; close: () => void; replaces?: string }) {
  const [iss, setIss] = useState<Issued | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const [phase, setPhase] = useState<"code" | "confirm" | "working" | "done" | "failed" | "gone">("code");
  const [err, setErr] = useState<string | null>(null);
  const [totp, setTotp] = useState("");
  const [now, setNow] = useState(Date.now());
  const [round, setRound] = useState(0);
  const live = useRef(true);
  const hosts = app.useHostless((s) => s.hosts);
  const [gone, setGone] = useState(""); // why the newcomer left before the approval
  const [arrival, setArrival] = useState(""); // the arrival's key (keyPrint), to match on the new device
  // The reverse join (Scan its code): scanning, sending the join link, sent; the new device then claims iss's code.
  const [reverse, setReverseState] = useState<null | "scan" | "sending" | "sent">(null);
  const reverseNow = useRef<typeof reverse>(null); // issuerPending reads it when the hello arrives
  const setReverse = (r: typeof reverse) => {
    reverseNow.current = r;
    setReverseState(r);
  };
  const [scanErr, setScanErr] = useState<string | null>(null);
  const [number, setNumber] = useState("");
  const [numberOK, setNumberOK] = useState(false);
  useEffect(() => {
    setArrival("");
    if (pending?.hello.sign) void keyPrint(fromB64(pending.hello.sign)).then((k) => live.current && setArrival(k));
  }, [pending]);

  useEffect(() => {
    live.current = true;
    let mine: Issued | null = null;
    setErr(null);
    setGone("");
    setPending(null);
    setPhase("code");
    setTotp("");
    setReverse(null);
    setScanErr(null);
    setNumber("");
    setNumberOK(false);
    void (async () => {
      try {
        const sys = app.get().sys!;
        mine = await issue(relayURL(), undefined, await app.memberKey());
        if (!live.current) return mine.cancel();
        setIss(mine);
        const ch = await mine.accept();
        const p = await issuerPending(ch, sys, await app.deviceKeys(), app.sysOps, async (s) => app.adopt(s), app.vouchMembers, () => reverseNow.current === "sending" || reverseNow.current === "sent"); // the join link went out: only a number-showing hello
        if (!live.current) return;
        setPending(p);
        setPhase("confirm");
        // The newcomer left while the person decides: say so, and nothing left to approve.
        void p.gone.then((why) => {
          if (!live.current) return;
          setGone(why === GAVE_UP ? `${p.hello.name} gave up the join.` : `${p.hello.name} left before it was approved: ${why}.`);
          setPhase((ph) => (ph === "confirm" ? "gone" : ph));
        });
      } catch (e) {
        if (!live.current) return;
        setErr(e instanceof WrongCodeError ? "Someone tried a wrong code, so this code is now spent. If that was not you, someone is guessing." : e instanceof Error ? e.message : String(e));
        setPhase("failed");
      }
    })();
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => {
      live.current = false;
      clearInterval(t);
      mine?.cancel();
    };
  }, [round]);

  const confirm = async () => {
    if (!pending) return;
    const sys = app.get().sys;
    if (sys?.totpPending && !(await checkTOTP(fromBase32(sys.totpPending), totp))) return setErr("That code is not right. Check the authenticator's clock, and type the code it shows now.");
    setPhase("working");
    setErr(null);
    try {
      await pending.confirmFirst(totp.replace(/\s/g, ""));
      setPhase("done");
      void store.refreshHosts().catch(() => {});
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
      setPhase("failed");
    }
  };

  // A code read by the camera: a new device's (Show a code) on this system's relay, else why not, in its words.
  const scanned = (text: string): boolean => {
    const sys = app.get().sys;
    const p = parseSlotLink(text);
    if (!p || !sys || !iss) {
      setScanErr("That is not a code a new device shows. On the new device, choose Join one I have, Show a code to scan.");
      return false;
    }
    if (!sameRelay(p.relay, sys.relay)) {
      const name = (r: string, other: string) => (relayOf(r).host === relayOf(other).host ? `${relayOf(r).scheme}//${relayOf(r).host}` : relayOf(r).host); // the scheme only when it is the difference
      setScanErr(`This code is for the relay at ${name(p.relay, sys.relay)}. This system is on ${name(sys.relay, p.relay)}, so it can't add that ${kind}.`);
      return false;
    }
    const sysOrigin = systemAt(app.get().relaySys, sys.relay);
    if (!sysOrigin) {
      setScanErr(`This system's relay is at an IP address (${sys.relay}), so the new device has no address to join at. Show this device's code instead.`);
      return false;
    }
    setScanErr(null);
    setReverse("sending");
    void (async () => {
      try {
        await sendSlot(relayURL(), p.secret, { name: sys.name, origin: sysOrigin, link: `#join=${iss.code}` }, await app.memberKey());
        if (live.current) setReverse("sent");
      } catch (e) {
        if (!live.current) return;
        const why = e instanceof Error ? e.message : String(e);
        setScanErr(why.charAt(0).toUpperCase() + why.slice(1) + ".");
        setReverse("scan");
      } finally {
        p.secret.fill(0);
      }
    })();
    return true;
  };
  const typedNumber = async () => {
    if (!pending) return;
    if (await pending.checkNumber(number)) return setNumberOK(true);
    setErr("The number did not match. Start again on the other device.");
    setPhase("failed");
  };

  const origin = relayURL();
  const line = iss ? `curl -fsSL ${origin}/install.sh | sh -s -- --pair ${iss.code} --relay ${origin}` : "";
  const left = iss ? Math.max(0, Math.round((iss.expires - now) / 1000)) : 0;
  const title = replaces ? `Pair ${replaces} again` : kind === "host" ? "Add a host" : "Add a device";
  const old = replaces ? hosts.find((h) => h.label === replaces) : undefined;
  const needHost = kind === "device" && hosts.length === 0;

  return (
    <>
      <h2>{title}</h2>
      {needHost && <p className="err">Add a host first: a host checks the authenticator code for every change, devices included.</p>}
      {phase === "code" && !needHost && (
        <>
          {!iss && <p className="muted">Asking the relay for a code…</p>}
          {iss && (
            <>
              {(replaces || (kind === "host" && !reverse)) && <p className="small">{replaces ? `On ${replaces}, run one of these (it joins the system again as a new host; then remove the old entry):` : "On the machine to add, run:"}</p>}
              {replaces ? (
                repairLines(iss.code, origin).map((c) => <CommandBlock key={c.line} c={c} />)
              ) : reverse === "scan" ? (
                <ScanCode onLink={scanned} />
              ) : reverse ? (
                <p className="small" role="status">
                  {reverse === "sending" ? `Sending this system's address to the new ${kind}…` : kind === "host" ? "Sent. On the host, answer y." : "Sent. On the new device, choose Join."}
                </p>
              ) : kind === "host" ? (
                <pre className="sysLine mono" aria-label="The install line">
                  {line}
                </pre>
              ) : (
                <DeviceLink code={iss.code} />
              )}
              {scanErr && <p className="err">{scanErr}</p>}
              {kind === "host" && !reverse && (
                <details className="small">
                  <summary>Download and check it first</summary>
                  <p>
                    The script is <a href={`${origin}/install.sh`} target="_blank" rel="noreferrer">{origin}/install.sh</a>: read it, then run it with <span className="mono">--pair {iss.code} --relay {origin}</span>. It downloads dun-acp from the release, checks its sha256 against the release manifest, installs it to ~/.local/bin, pairs it, and starts it as a user service. The code is{" "}
                    <span className="mono">{iss.code}</span>.
                  </p>
                </details>
              )}
              {reverse !== "scan" && (
                <p className="muted small" role="status">
                  Waiting for the {kind}… The code works once and expires in {Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")}.
                </p>
              )}
            </>
          )}
          <Buttons>
            <button onClick={close}>Cancel</button>
            {!replaces && iss && !reverse && <button onClick={() => (setScanErr(null), setReverse("scan"))}>Scan its code</button>}
            {reverse === "scan" && <button onClick={() => (setScanErr(null), setReverse(null))}>Show this device's code</button>}
          </Buttons>
        </>
      )}
      {phase === "confirm" && pending && pending.needsNumber && !numberOK && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void typedNumber();
          }}
        >
          <p>
            {pending.reverse ? "This device showed you its code. " : ""}Type the number shown on <strong>{pending.hello.name}</strong>.
          </p>
          <label className="sr" htmlFor="joinNumber">
            The number shown on {pending.hello.name}
          </label>
          <input id="joinNumber" className="mono sysNumber" inputMode="numeric" autoComplete="off" maxLength={2} value={number} onChange={(e) => setNumber(e.target.value.replace(/\D/g, ""))} autoFocus />
          <Buttons>
            <button
              type="button"
              onClick={() => void pending.refuse().finally(close)} // told before the dialog closes the pairing
            >
              Refuse
            </button>
            <button className="primary" type="submit" disabled={number.length !== 2}>
              Next
            </button>
          </Buttons>
        </form>
      )}
      {(phase === "confirm" || phase === "working") && pending && !pending.first && (!pending.needsNumber || numberOK) && (
        <Approve
          ask={pending.ask()}
          action={pending.hello.kind === "host" ? "Add the host" : "Add the device"}
          before={() => pending.admit()}
          gate={() => pending.commit()}
          onCancel={() => {
            void pending.refuse();
            close();
          }}
          cancelLabel="Refuse"
          onDone={async (r) => {
            setPhase("working");
            try {
              await pending.join({ approved: r.approved, at: r.at }, r.approval);
              setPhase("done");
              void store.refreshHosts().catch(() => {});
            } catch (e) {
              setErr(e instanceof Error ? e.message : String(e));
              setPhase("failed");
            }
          }}
        >
          {pending.reverse ? (
            <p>
              Add <strong>{pending.hello.name}</strong> to <strong>{app.get().sys?.name}</strong>? This device showed you its code.
            </p>
          ) : (
            <p>
              {pending.hello.kind === "host" ? "Host" : "Device"} <strong>{pending.hello.name}</strong> wants to join <strong>{app.get().sys?.name}</strong>.
            </p>
          )}
          {pending.hello.kind === "device" && arrival && !pending.needsNumber && (
            <p className="small">
              Its key: <span className="mono">{arrival}</span>. The new device shows the same; if not, refuse it.
            </p>
          )}
        </Approve>
      )}
      {(phase === "confirm" || phase === "working") && pending && pending.first && (!pending.needsNumber || numberOK) && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void confirm();
          }}
        >
          <p>
            Host <strong>{pending.hello.name}</strong> wants to join <strong>{app.get().sys?.name}</strong>: its first host.
          </p>
          <label htmlFor="addTotp">The authenticator's code</label>
          <input id="addTotp" className="mono" inputMode="numeric" autoComplete="one-time-code" value={totp} onChange={(e) => setTotp(e.target.value)} maxLength={8} autoFocus disabled={phase === "working"} />
          {err && <p className="err">{err}</p>}
          <Buttons>
            <button
              type="button"
              disabled={phase === "working"}
              onClick={() => {
                void pending.refuse();
                close();
              }}
            >
              Refuse
            </button>
            <button className="primary" type="submit" disabled={phase === "working" || totp.replace(/\s/g, "").length !== 6}>
              Add the host
            </button>
          </Buttons>
        </form>
      )}
      {phase === "done" && pending && (
        <>
          <p role="status">
            <strong>{pending.hello.name}</strong> is in the system{pending.hello.kind === "host" ? "; its agents show in the side bar." : "."}
          </p>
          {old && old.state !== "open" && (
            <p className="small">
              The old entry for {replaces} is still in the system and down. Remove it (approved again: each code works once).
            </p>
          )}
          <Buttons>
            {old && old.state !== "open" ? (
              <button
                onClick={() => {
                  close();
                  openHost(old.label, "remove");
                }}
              >
                Remove the old {replaces}…
              </button>
            ) : null}
            <button className="primary" onClick={close} autoFocus>
              Done
            </button>
          </Buttons>
        </>
      )}
      {phase === "gone" && (
        <>
          <p role="status">{gone}</p>
          <Buttons>
            <button onClick={close} autoFocus>
              Close
            </button>
          </Buttons>
        </>
      )}
      {phase === "failed" && (
        <>
          <p className="err" role="alert">
            {err}
          </p>
          <Buttons>
            <button onClick={close}>Close</button>
            <button className="primary" onClick={() => setRound((r) => r + 1)}>
              New code
            </button>
          </Buttons>
        </>
      )}
    </>
  );
}

/** The side bar's part: the system's name and its two actions. */
export function SystemNav({ done }: { done: (f: () => void) => () => void }) {
  const sys = app.useHostless((s) => s.sys);
  const release = app.useHostless((s) => s.release);
  const adm = app.useHostless((s) => s.admission);
  const admErr = app.useHostless((s) => s.admissionError);
  const inviteOnly = app.useHostless((s) => s.invite);
  if (!sys) return null;
  return (
    <div className="sysNav">
      {!release && (
        <div className="small">
          <AppRelease />
        </div>
      )}
      {adm?.invite && !adm.admitted && !adm.revoked && (
        <button className="navMore sysNavWarn" onClick={done(() => app.openDialog({ kind: "system", redeem: true }))} title="This relay is invite-only and does not admit this system">
          Not admitted: redeem an invite
        </button>
      )}
      {adm?.revoked && (
        <button className="navMore sysNavWarn" onClick={done(() => app.openDialog({ kind: "system" }))} title="The relay's operator removed this system from this relay">
          Removed from this relay: forget it
        </button>
      )}
      {!adm && admErr && inviteOnly && (
        <button className="navMore sysNavWarn" onClick={done(() => app.openDialog({ kind: "system", redeem: true }))} title={"The relay's admission check failed: " + admErr}>
          Relay check failed: redeem an invite?
        </button>
      )}
      <div className="sysNavRow">
        <button className="navMore" onClick={done(() => app.openDialog({ kind: "addDevice" }))}>
          Add a device
        </button>
        <button className="navMore" onClick={done(() => store.openNewHost())}>
          Add a host
        </button>
      </div>
    </div>
  );
}
