// A file read's output, taken apart so its code can be coloured: agents
// send the file's text bare, in a Markdown fence, or as numbered lines
// ("12\t…", "    12→…"), sometimes under a header line ("a.ts: 99 lines").

export interface Readout {
  head: string[]; // lines before the code (a fence, a header), shown as they are
  gutter: string[]; // each code line's number prefix, "" when none
  code: string; // the file's text, what is coloured
  tail: string[]; // lines after it (the closing fence)
}

const NUM = /^(\s*\d+(?:\t|→|: |\| ))/;

export function readout(text: string): Readout {
  let ls = text.replace(/\n+$/, "").split("\n");
  const head: string[] = [];
  const tail: string[] = [];
  const fence = /^(`{3,}|~{3,})[^`]*$/.exec(ls[0] ?? "");
  if (fence && ls.length > 1 && ls[ls.length - 1].trim() === fence[1]) {
    head.push(ls[0]);
    tail.push(ls[ls.length - 1]);
    ls = ls.slice(1, -1);
  }
  // Numbered when every line, perhaps after one header line, has a number.
  const numbered = (from: number) => ls.length > from && ls.slice(from).every((l) => NUM.test(l));
  const from = numbered(0) ? 0 : numbered(1) ? 1 : -1;
  if (from < 0) return { head, gutter: ls.map(() => ""), code: ls.join("\n"), tail };
  head.push(...ls.slice(0, from));
  const body = ls.slice(from);
  const gutter = body.map((l) => NUM.exec(l)![1]);
  return { head, gutter, code: body.map((l, i) => l.slice(gutter[i].length)).join("\n"), tail };
}
