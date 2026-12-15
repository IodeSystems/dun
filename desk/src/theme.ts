// The desk's themes: the amber 5c (styles.css :root) is the default; the
// others are takes on the dark-variants gallery (person, 2026-12-14), as
// [data-theme] blocks on the same variables. The pick is remembered per
// browser; applied at import so the first paint is already themed.

export const THEMES = ["amber", "ember", "stone", "contrast", "sepia"] as const;
export type Theme = (typeof THEMES)[number];

const KEY = "dun.theme";

export function getTheme(): Theme {
  try {
    const t = localStorage.getItem(KEY);
    return (THEMES as readonly string[]).includes(t ?? "") ? (t as Theme) : "amber";
  } catch {
    return "amber";
  }
}

/** Put the theme on the document; the default needs no attribute. */
export function applyTheme(t: Theme) {
  if (t === "amber") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = t;
}

export function setTheme(t: Theme) {
  try {
    localStorage.setItem(KEY, t);
  } catch {
    /* a private window that will not save: theme it for this visit */
  }
  applyTheme(t);
}

/** The next theme around the ring (the foot's Theme button walks them). */
export function nextTheme(t: Theme): Theme {
  return THEMES[(THEMES.indexOf(t) + 1) % THEMES.length];
}

applyTheme(getTheme());