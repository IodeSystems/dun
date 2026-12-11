// A file read's output, taken apart so its code can be coloured: agents
// send the file's text bare, in a Markdown fence, or as numbered lines
// ("12\t…", "    12→…"), sometimes under a header line ("a.ts: 99 lines").

export interface Readout {
  head: string[]; // lines before the code (a header), shown as they are; a fence is dropped
  gutter: string[]; // each code line's number prefix as sent, "" when none
  nums: string[]; // each code line's number alone ("12"), "" when none
  code: string; // the file's text, what is coloured
  tail: string[]; // lines after it; a closing fence is dropped
}

const NUM = /^(\s*\d+(?:\t|→|: |\| ))/;

export function readout(text: string): Readout {
  let ls = text.replace(/\n+$/, "").split("\n");
  const head: string[] = [];
  const tail: string[] = [];
  const fence = /^(`{3,}|~{3,})[^`]*$/.exec(ls[0] ?? "");
  if (fence && ls.length > 1 && ls[ls.length - 1].trim() === fence[1]) {
    ls = ls.slice(1, -1); // the fence is the agent's wrapping, not the file
  }
  // Numbered when every line, perhaps after one header line, has a number.
  const numbered = (from: number) => ls.length > from && ls.slice(from).every((l) => NUM.test(l));
  const from = numbered(0) ? 0 : numbered(1) ? 1 : -1;
  if (from < 0) return { head, gutter: ls.map(() => ""), nums: ls.map(() => ""), code: ls.join("\n"), tail };
  head.push(...ls.slice(0, from));
  const body = ls.slice(from);
  const gutter = body.map((l) => NUM.exec(l)![1]);
  const nums = gutter.map((g) => /\d+/.exec(g)![0]);
  return { head, gutter, nums, code: body.map((l, i) => l.slice(gutter[i].length)).join("\n"), tail };
}
