// The keyboard's UI: its settings (in the Keyboard shortcuts table and the
// System dialog's Keyboard part), the table itself, and the intro card.

import { useEffect } from "react";
import * as store from "../store";
import { STEPS } from "./intro";
import * as prefs from "./prefs";
import { keyTable, paletteKeys } from "./table";
import * as kui from "./ui";
import "./keys.css";
import { SideBarSettings } from "../nav/SideBarSettings";
import { ScriptSettings } from "../browser/ScriptSettings";
import { SubAgentsSettings } from "../agents/SubAgentsSettings";
import { NotifySettings } from "../nav/NotifySettings";

/** Emacs keys in text boxes; on a Mac, Option as Meta. Kept in this browser. */
export function KeyboardSettings() {
  prefs.usePrefs();
  const emacs = prefs.emacsOn();
  return (
    <fieldset className="kbSettings">
      <legend>Keyboard</legend>
      <label>
        <input type="checkbox" checked={emacs} onChange={(e) => prefs.setEmacs(e.target.checked)} /> Emacs keys in text boxes
      </label>
      {prefs.mac && (
        <label className={emacs ? "" : "off"} title="Off: Option types its characters (⌥B is ∫), and Esc, then the letter, is Meta">
          <input type="checkbox" disabled={!emacs} checked={emacs && prefs.optionMetaPref()} onChange={(e) => prefs.setOptionMeta(e.target.checked)} /> Option as Meta
        </label>
      )}
      <p className="small muted">Kept in this browser.</p>
    </fieldset>
  );
}

/** The Keyboard shortcuts table: every key, this platform's, and the settings. */
export function KeysHelp() {
  const open = kui.useUI((u) => u.help);
  prefs.usePrefs();
  if (!open) return null;
  const close = () => kui.openHelp(false);
  return (
    <div className="scrim" onMouseDown={close}>
      <div
        className="kbHelp"
        role="dialog"
        aria-label="Keyboard shortcuts"
        onMouseDown={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            close();
          }
        }}
      >
        <h2>Keyboard shortcuts</h2>
        {keyTable(prefs.mac, prefs.altIsMeta()).map((s) => (
          <section key={s.title}>
            <h3>{s.title}</h3>
            <table>
              <tbody>
                {s.rows.map((r) => (
                  <tr key={r.keys + r.what}>
                    <td>{r.keys && <kbd>{r.keys}</kbd>}</td>
                    <td>{r.what}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        ))}
        <KeyboardSettings />
        <SideBarSettings />
        <NotifySettings />
        <ScriptSettings />
        <SubAgentsSettings />
        <div className="kbButtons">
          <button onClick={() => kui.showIntro()}>Keyboard intro</button>
          <button className="primary" autoFocus onClick={close}>
            Done
          </button>
        </div>
      </div>
    </div>
  );
}

/** The intro's events from the desk's state: the palette opening, keyboard mode coming on and going off. */
function useIntroWatch() {
  useEffect(() => {
    let prev = store.get();
    return store.subscribe(() => {
      const s = store.get();
      if (s.switcher && !prev.switcher) kui.introEvent("palette-open");
      if (s.mode && !prev.mode) kui.introEvent("mode-on");
      if (!s.mode && prev.mode) kui.introEvent("mode-off");
      prev = s;
    });
  }, []);
}

/** The intro: a card by the bottom bar, never a dialog (the desk keeps its keys). */
export function KeysIntro() {
  useIntroWatch();
  const intro = kui.useUI((u) => u.intro);
  prefs.usePrefs();
  useEffect(() => kui.introIfDue(), []);
  if (!intro) return null;
  const mac = prefs.mac;
  const altMeta = prefs.altIsMeta();
  const [p] = paletteKeys(mac, altMeta);
  const altX = mac ? (altMeta ? "⌥X" : null) : "Alt X";
  const steps = [
    <>
      <h3>Open the palette</h3>
      <p className="kbGone">Shift Shift is gone: it is now {mac ? "⌘K" : "Alt X"} twice.</p>
      <p>
        Press <kbd>{p}</kbd>
        {mac && altX && (
          <>
            {" "}
            or <kbd>{altX}</kbd>
          </>
        )}
        {!mac && (
          <>
            {" "}
            (anywhere, even in a text box), or <kbd>Ctrl K</kbd> outside one
          </>
        )}
        : sessions, windows, files, and <kbd>&gt;</kbd> for commands.
      </p>
    </>,
    <>
      <h3>Keyboard mode</h3>
      <p>
        With the palette open and empty, press <kbd>{p}</kbd> again. Then <kbd>h</kbd> / <kbd>l</kbd> move between panes, and <kbd>Esc</kbd> leaves.
      </p>
      <p className="kbChecks small">
        <span className={intro.entered ? "ok" : ""}>{intro.entered ? "✓" : "○"} on</span>
        <span className={intro.moved ? "ok" : ""}>{intro.moved ? "✓" : "○"} moved</span>
        <span>○ Esc</span>
      </p>
    </>,
    <>
      <h3>In a text box</h3>
      <p>
        Emacs keys: <kbd>Ctrl A</kbd> / <kbd>Ctrl E</kbd> line start and end, <kbd>Ctrl K</kbd> kills to the end, <kbd>Ctrl Y</kbd> yanks it back, <kbd>{mac ? "⌥W" : "Alt W"}</kbd> copies. Try one in the message box.
      </p>
      {mac && <p className="small muted">On a Mac, Option is Meta (⌥W, ⌥B…); with Option as Meta off, press Esc, then the letter.</p>}
    </>,
    <>
      <h3>Where it all is</h3>
      <p>
        The palette's <kbd>&gt; Keyboard shortcuts</kbd> has every key and the settings (Emacs keys{mac ? ", Option as Meta" : ""}).
      </p>
      <p>
        <button className="linkish" onClick={() => kui.openHelp()}>
          Open Keyboard shortcuts
        </button>
      </p>
    </>,
  ];
  return (
    <div className="kbIntro" role="region" aria-label="Keyboard intro" data-keymode>
      {steps[intro.step]}
      <div className="kbFoot">
        <button onClick={() => kui.introEvent("skip")}>Skip</button>
        <span className="kbDots" aria-label={`Step ${intro.step + 1} of ${STEPS}`}>
          {Array.from({ length: STEPS }, (_, i) => (
            <span key={i} className={i === intro.step ? "on" : i < intro.step ? "done" : ""} />
          ))}
        </span>
        <button className="primary" onClick={() => kui.introEvent("next")}>
          {intro.step + 1 === STEPS ? "Done" : "Next"}
        </button>
      </div>
    </div>
  );
}
