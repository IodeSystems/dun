import "./debug/boot"; // first: the debug panel's network, error and long-task hooks (debug/)
import "./theme"; // before the app: the remembered theme, on the document before the first paint
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";
import { startChime } from "./chime";
import { checkDeskSoon, deskBuild, startVersionCheck } from "./version";
import * as store from "./store";
import * as hostless from "./relay/app";
import { startBack } from "./back";
import { startPopouts } from "./popout";
import { startApp } from "./pwa";
import { startNotify } from "./notify";
import { Prof } from "./debug/prof";
import { ROOT, rec } from "./debug/recorder";
import { Boundary } from "./debug/Boundary";
import { setAsksView } from "./asks/toggle";
import { buildReport, context } from "./debug/report";
import { startShare } from "./debug/share";
import { startErrorReports } from "./debug/reports";
import { rtcWords } from "./relay/pathplan";
import { b64url } from "./relay/bytes";
import { ownOrigins, placeOf } from "./shell/origin";
import { takeCreate, takeJoin } from "./shell/systems";
import { Landing } from "./shell/Landing";

// Where this page is (shell/origin.ts): an apex with no system of its own
// is the landing page and nothing else; a system's own origin may have
// been sent to make a new system (shell/systems.ts newSystem) or to join
// one (joinLink): a join code is taken from the address before anything
// else runs, wherever this page is, and used only at a system's origin.
const place = placeOf();
const sentHash = location.hash;
const sentJoin = takeJoin(sentHash);
void (async () => {
  if (place.kind === "apex" && !store.popoutId && (await hostless.detect()) && !(await hostless.holdsSystem()) && (await ownOrigins(place.apex))) {
    createRoot(document.getElementById("root")!).render(
      <StrictMode>
        <Landing apex={place.apex} />
      </StrictMode>,
    );
    return;
  }
  if (place.kind === "system") {
    const c = await takeCreate(place.label, sentHash);
    if (c) hostless.setCreate({ id: b64url(c.id), name: c.name });
    else if (sentJoin) hostless.setJoin(sentJoin);
  }
  startDesk();
})();

function startDesk() {
startChime();
// The dun-acp serving this desk: the app's own (hostless), else this
// gateway's host; when it changes (an update restarted it), its desk may
// have too.
const servingVersion = (): string => (hostless.active() ? hostless.get().version : (store.get().hosts.find((h) => h.self)?.version ?? ""));
startVersionCheck(async () => {
  if (hostless.active()) await hostless.detect();
  else await store.refreshHosts();
  return servingVersion();
});
let lastVersion = "";
store.subscribe(() => {
  const v = servingVersion();
  if (v && lastVersion && v !== lastVersion) checkDeskSoon();
  if (v) lastVersion = v;
});
startBack();
startPopouts();
startApp();
startNotify();

// The debug panel's context, the hostless tunnels' states, pop-outs of the
// panel, and uncaught errors to the tracker where the server has one (debug/).
context.get = () => {
  const st = store.get();
  return {
    desk: deskBuild(),
    serving: servingVersion(),
    hostless: hostless.active(),
    hosts: st.hosts.map((h) => ({ name: h.name, version: h.version ?? "", reachable: h.reachable, agents: h.agents.map((a) => ({ name: a.name, version: a.version ?? "" })) })),
  };
};
hostless.subscribe(() => {
  for (const h of hostless.get().hosts) rec.tunnel(h.label, { state: h.state, path: h.path, why: h.why, direct: h.direct.state, webrtc: rtcWords(h.rtc), handshakeMs: h.handshakeMs as Record<string, number> });
});
if (!store.popoutId) startShare();
// The recorder from the browser's console: dunDebug.report() is what the
// panel's Download gives (redacted).
(globalThis as any).dunDebug = { report: () => buildReport(), commits: () => rec.totalCommits, rec };
startErrorReports();

// The graphs' renders put the desk into a node's state on load (uxstate.ts):
// only in the sandbox's build (VITE_UX_STATE=1, bin/ux-desk render); a
// release build has neither this branch nor the module.
if (import.meta.env.VITE_UX_STATE === "1") void import("./uxstate").then((m) => m.startUxState());

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {/* Try again draws Sessions: a broken Asks view, whose switch is kept in this browser, must never draw itself again (principle 12). */}
    <Boundary where="desk" onReset={() => setAsksView(false)}>
      <Prof id={ROOT}>
        <App />
      </Prof>
    </Boundary>
  </StrictMode>,
);
}
