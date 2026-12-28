// The phone shell's ratchet (docs/dun-acp.md "The phone shell", "The
// checks"; Carl 2026-12-27): counts what the shell replaces, in the
// desk's sources, against ratchet.json. A count above its number fails:
// new code goes through the shell and its tokens. A count below is said
// on stderr, for ratchet.json to be lowered in the same commit. Phase g
// turns the counts that reach 0 into a plain fail.
//
//   dashed      `dashed` in any stylesheet: no dashed borders
//   rawColour   a #hex, rgb() or hsl() colour in a stylesheet but
//               styles.css (the tokens' own)
//   pinned      `position: sticky|fixed` outside shell.css
//   phoneSel    a `.phone ` or `.phone.` selector outside shell.css
//   phoneRead   a read of the store's phone (st.phone, s.phone,
//               state.phone, store.get().phone) outside the frames
//               (src/phone/, src/frame/) and tests

import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = "src"; // vitest runs in desk/

function walk(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n);
    if (statSync(p).isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

const count = (text: string, re: RegExp) => text.match(re)?.length ?? 0;
const noComments = (css: string) => css.replace(/\/\*[\s\S]*?\*\//g, "");

/** Each count, and the files it comes from (for the message). */
export function measure(): Record<string, { n: number; files: Record<string, number> }> {
  const files = walk(SRC);
  const out: Record<string, { n: number; files: Record<string, number> }> = {};
  const add = (k: string, f: string, n: number) => {
    out[k] ??= { n: 0, files: {} };
    if (!n) return;
    out[k].n += n;
    out[k].files[relative(SRC, f)] = n;
  };
  for (const k of ["dashed", "rawColour", "pinned", "phoneSel", "phoneRead"]) out[k] = { n: 0, files: {} };
  for (const f of files) {
    const base = f.split("/").pop()!;
    if (f.endsWith(".css")) {
      const css = noComments(readFileSync(f, "utf8"));
      add("dashed", f, count(css, /\bdashed\b/g));
      if (base !== "styles.css") add("rawColour", f, count(css, /#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(/g));
      if (base !== "shell.css") {
        add("pinned", f, count(css, /position:\s*(?:sticky|fixed)\b/g));
        add("phoneSel", f, count(css, /\.phone[ .]/g));
      }
    } else if (/\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !/^src\/(phone|frame)\//.test(f)) {
      add("phoneRead", f, count(readFileSync(f, "utf8"), /\b(?:st|s|state|store\.get\(\))\.phone\b/g));
    }
  }
  return out;
}

describe("the phone shell's ratchet", () => {
  it("no count rises above ratchet.json's", () => {
    const want = JSON.parse(readFileSync("src/phone/ratchet.json", "utf8")) as Record<string, number>;
    const got = measure();
    const risen: string[] = [];
    for (const [k, { n, files }] of Object.entries(got)) {
      const max = want[k];
      if (max === undefined) risen.push(`${k}: ${n}, no number in ratchet.json`);
      else if (n > max) risen.push(`${k}: ${n}, above ${max}; in ${JSON.stringify(files)}`);
      else if (n < max) process.stderr.write(`ratchet: ${k} is ${n}, below ${max}: lower it in src/phone/ratchet.json\n`);
    }
    expect(risen).toEqual([]);
  });
});
