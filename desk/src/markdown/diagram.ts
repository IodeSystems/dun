// A diagram block's state while its text changes. A reply streams, so the
// block's text grows and most partial texts are not yet a diagram: it is
// drawn once the text rests, the last good drawing stays (stale) while a
// newer text fails, and only a text that has rested failing for a while is
// called an error (the block then shows its source with a note).

import type { Rendered } from "./mermaid";

export interface DiagramState {
  svg: string | null; // the drawing shown, current or stale
  stale: boolean; // svg is of an earlier text
  error: string | null; // the text has rested and does not parse
}

export const REST_MS = 250; // the text unchanged this long is drawn
export const GRACE_MS = 1500; // a failing text unchanged this much longer is an error

export class Diagram {
  private text = "";
  private good: string | null = null;
  private timers: ReturnType<typeof setTimeout>[] = [];
  private gone = false;
  state: DiagramState = { svg: null, stale: false, error: null };

  constructor(
    private render: (text: string) => Promise<Rendered>,
    private onChange: (s: DiagramState) => void,
    shown: string | null = null, // a drawing already on screen, of the first text
  ) {
    this.good = shown;
    if (shown) this.state = { svg: shown, stale: false, error: null };
  }

  /** The block's text now. */
  set(text: string) {
    if (text === this.text) return;
    this.text = text;
    this.clear();
    this.timers.push(setTimeout(() => void this.draw(text), REST_MS));
  }

  dispose() {
    this.gone = true;
    this.clear();
  }

  private clear() {
    this.timers.forEach(clearTimeout);
    this.timers = [];
  }

  private emit(s: DiagramState) {
    this.state = s;
    if (!this.gone) this.onChange(s);
  }

  private async draw(text: string) {
    const r = await this.render(text);
    if (this.gone || text !== this.text) return; // a newer text is on its way
    if ("svg" in r) {
      this.good = r.svg;
      this.emit({ svg: r.svg, stale: false, error: null });
      return;
    }
    // Keep what was shown; call it an error only if the text stays as it is.
    if (this.good) this.emit({ svg: this.good, stale: true, error: null });
    this.timers.push(
      setTimeout(() => {
        if (text === this.text) this.emit({ svg: null, stale: false, error: r.error });
      }, GRACE_MS),
    );
  }
}
