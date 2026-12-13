import { snippetModes, setSnippetMode, useSnippetMode } from "./snippet";

/** The side bar's setting (snippet.ts), beside the keyboard's (keymap/KeysUI.tsx KeyboardSettings). */
export function SideBarSettings() {
  const mode = useSnippetMode();
  return (
    <fieldset className="kbSettings" role="radiogroup" aria-label="Side bar: under each session's name">
      <legend>Side bar: under each session's name</legend>
      {snippetModes.map((m) => (
        <label key={m.id} title={m.tip}>
          <input type="radio" name="navSnippet" checked={mode === m.id} onChange={() => setSnippetMode(m.id)} /> {m.label}
        </label>
      ))}
      <p className="small muted">Kept in this browser.</p>
    </fieldset>
  );
}
