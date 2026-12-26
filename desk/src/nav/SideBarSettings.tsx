import { setGrouping, useGrouping } from "./grouping";
import { snippetModes, setSnippetMode, useSnippetMode } from "./snippet";
import { ACTIVE_DEFAULT, ACTIVE_MAX, setActiveCount, useActiveCount } from "./tiers";

/** The side bar's settings (snippet.ts, grouping.ts, tiers.ts), beside the keyboard's (keymap/KeysUI.tsx KeyboardSettings). */
export function SideBarSettings() {
  const mode = useSnippetMode();
  const grouping = useGrouping();
  const count = useActiveCount();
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
        <label title="Needs you first, then Pinned, then each folder's sessions under its name, its recent ones last">
          <input type="checkbox" checked={grouping} onChange={(e) => setGrouping(e.currentTarget.checked)} /> Group by what was asked
        </label>
        <label title={`Besides those that need you; the rest are in Recent. ${ACTIVE_DEFAULT} by default.`}>
          Active: the latest
          <input
            type="number"
            min={0}
            max={ACTIVE_MAX}
            step={1}
            value={count}
            aria-label="Active: how many of the latest sessions"
            onChange={(e) => {
              const n = e.currentTarget.valueAsNumber;
              if (Number.isInteger(n)) setActiveCount(Math.min(ACTIVE_MAX, Math.max(0, n)));
            }}
          />
          sessions
        </label>
        <p className="small muted">Kept in this browser.</p>
      </fieldset>
    </>
  );
}
