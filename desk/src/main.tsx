import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";
import { startChime } from "./chime";
import { checkDeskSoon, startVersionCheck } from "./version";
import * as store from "./store";
import * as hostless from "./relay/app";
import { startBack } from "./back";
import { startPopouts } from "./popout";
import { startApp } from "./pwa";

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

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
