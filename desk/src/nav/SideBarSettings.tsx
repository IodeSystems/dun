import { setGrouping, useGrouping } from "./grouping";
import { snippetModes, setSnippetMode, useSnippetMode } from "./snippet";

/** The side bar's settings (snippet.ts, grouping.ts), beside the keyboard's (keymap/KeysUI.tsx KeyboardSettings). */
export function SideBarSettings() {
  const mode = useSnippetMode();
  const grouping = useGrouping();
  return (
    <>
      <fieldset className="kbSettings" role="radiogroup" aria-label="Side bar: under each session's name">
        <legend>Side bar: under each session's name</legend>
        {snippetModes.map((m) => (
          <label key={m.id} title={m.tip}>
            <input type="radio" name="navSnippet" checked={mode === m.id} onChange={() => setSnippetMode(m.id)} /> {m.label}
          </label>
        ))}
        <p className="small muted">Kept in this browser.</p>
      </fieldset>
      <fieldset className="kbSettings">
        <legend>Side bar: sessions</legend>
        <label title="Needs you first, then Pinned, then each folder's sessions under its name, then Earlier">
          <input type="checkbox" checked={grouping} onChange={(e) => setGrouping(e.currentTarget.checked)} /> Group by what was asked
        </label>
        <p className="small muted">Kept in this browser.</p>
      </fieldset>
    </>
  );
}
