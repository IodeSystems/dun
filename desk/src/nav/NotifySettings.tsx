import { blocker, notifyEnv, setTitles, turnOff, turnOn, useNotify } from "../notify";

/** The settings' Notifications row (notify.ts): Off, On (this device), and Show titles once on. */
export function NotifySettings() {
  const v = useNotify();
  const on = v.prefs.on;
  const why = v.note || blocker(notifyEnv());
  return (
    <div className="notifyRow" role="radiogroup" aria-label="Notifications">
      <div className="notifyLine">
        <span>Notifications</span>
        <label>
          <input type="radio" name="notify" checked={!on} onChange={() => void turnOff()} /> Off
        </label>
        <label>
          <input type="radio" name="notify" checked={on} onChange={() => void turnOn()} /> On (this device)
        </label>
      </div>
      {on && (
        <label className="notifySub" title="Show what each one asks; off, a notification says only how many and of what kind (it may show on a lock screen)">
          <input type="checkbox" checked={v.prefs.titles} onChange={(e) => void setTitles(e.target.checked)} /> Show titles
        </label>
      )}
      {why && <p className="small muted">{why}</p>}
    </div>
  );
}
