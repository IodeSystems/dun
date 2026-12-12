// A click in a session tile on desktop that lands on nothing focusable (the
// transcript's text, the gaps between messages) puts the caret in the
// prompt, as a click on a chat window does. Not when the click took focus
// itself (a button, link, field, summary), nor when it ended a text
// selection, which the focus would not undo but which the person is
// probably about to copy.
const TAKES_FOCUS =
  "button, a[href], input, textarea, select, summary, label, [contenteditable]:not([contenteditable=false]), [tabindex], [role=button], [role=menu], [role=menuitem], [role=listbox], [role=option], [role=dialog], .xterm, iframe, canvas, video";

export function caretOnClick(target: EventTarget | null, root: Element, sel: Selection | null): boolean {
  if (!(target instanceof Element) || !root.contains(target)) return false;
  const hit = target.closest(TAKES_FOCUS);
  if (hit && root.contains(hit) && hit !== root) return false;
  if (sel && !sel.isCollapsed && sel.toString().trim() !== "") return false;
  return true;
}
