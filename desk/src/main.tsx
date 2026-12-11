import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";
import { startChime } from "./chime";
import { startVersionCheck } from "./version";
import { startBack } from "./back";
import { startPopouts } from "./popout";

startChime();
startVersionCheck();
startBack();
startPopouts();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
