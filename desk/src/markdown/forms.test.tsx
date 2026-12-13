import { renderToStaticMarkup } from "react-dom/server";
import { prerender } from "react-dom/static";
import { describe, expect, it } from "vitest";
import { readForms } from "@localix-ai/flowdown/quiz";
import { answerMessage, answersOf, formAnswers, readAnswers } from "./answers";
import { growing, hasWidgets, tailFence } from "./fences";
import { FormHostContext, ItemAt, saidAfter, type FormHost } from "./formhost";
import MdForm from "./MdForm";
import { ALLOWED_ACTIONS, decide, sendMessage } from "./widgets";

// Markdown.tsx imports the store (through openFile), which wants a browser.
(globalThis as any).location ??= { host: "test", href: "http://test/" };
const { Markdown } = await import("./Markdown");

const ASK = "```ask Which database?\n- Postgres\n- SQLite\n- Other: ___\n```";
const QUIZ = "```quiz Primes {#p}\n## Which are prime?\n- [x] 2\n- [ ] 4\n- [x] 5\n\nTwo and five have no divisors but one and themselves.\n\n## Name a prime above 10\n- [x] 11\n- [x] 13\n```";

/** A message drawn to its end, its lazy parts loaded. */
async function full(node: React.ReactNode): Promise<string> {
  const { prelude } = await prerender(<>{node}</>);
  return await new Response(prelude).text();
}

const host = (said: string[], sent: string[] = []): FormHost => ({ skey: "k", agent: "fake", send: (t) => sent.push(t), after: () => said });
const form = (md: string) => readForms(md)[0]!;
const view = (fence: string, h: FormHost | null, growingNow = false) => {
  const [, kind, meta] = /^```(\w+) ?(.*)\n/.exec(fence)!;
  const body = fence.slice(fence.indexOf("\n") + 1, fence.lastIndexOf("```"));
  return renderToStaticMarkup(
    <FormHostContext.Provider value={h}>
      <ItemAt.Provider value={0}>
        <MdForm kind={kind as "ask"} body={body} meta={meta} growing={growingNow} md={(t) => <i>{t}</i>} fallback={<pre>code</pre>} />
      </ItemAt.Provider>
    </FormHostContext.Provider>,
  );
};

describe("a fence becomes a form", () => {
  it("draws a one-answer ask as a choice list: numbered answers, Something else… as a text row, no Submit", () => {
    const h = view(ASK, host([]));
    expect(h).toContain('class="mdForm"');
    expect(h).toContain('<div class="chQ">Which database?</div>');
    expect(h).toMatch(/chNum">1<.*Postgres.*chNum">2<.*SQLite.*chNum">3<.*placeholder="Something else…"/s);
    expect(h).not.toContain("Submit");
    expect(h).not.toContain("answered");
  });
  it("draws a quiz's questions with checkboxes where several are right, Send at the right, and no key", () => {
    const h = view(QUIZ, host([]));
    expect(h).toContain("2 questions");
    expect(h).toMatch(/Which are prime\?.*type="checkbox"/s);
    expect(h).toMatch(/<button type="submit" class="primary"[^>]*>Send<\/button><\/div><\/form>$/);
    expect(h).not.toContain("right"); // the answer key shows only once answered
    expect(h).not.toContain("Two and five"); // nor the explanation
  });
  it("keeps a fence with no list as code, and waits for a fence still written", () => {
    expect(view("```ask Hi\njust words\n```", host([]))).toBe("<pre>code</pre>");
    expect(view(ASK, host([]), true)).toContain("being written");
    expect(view(ASK, host([]), true)).toContain('aria-busy="true"'); // not answerable yet
    expect(view(QUIZ, host([]), true)).toMatch(/<button type="submit" class="primary" disabled=""/);
  });
  it("is drawn through Markdown once its module loads", async () => {
    const h = await full(<Markdown text={"Pick one:\n\n" + ASK} cwd="/w" host="h" />);
    expect(h).toContain("mdForm");
    expect(h).toContain("Postgres");
    expect(h).not.toContain('class="mdCode');
  });
});

describe("the answer as a message", () => {
  it("says a pick, the person's own words and several picks", () => {
    const a = form(ASK);
    const own = answerMessage(a, answersOf(a, [{ choice: [2], text: "DuckDB" }]));
    expect(own).toBe('Answers to "Which database?":\n- Which database?: Other: DuckDB');
    expect(answerMessage(a, answersOf(a, [{ choice: [0], text: "" }]))).toBe('Answers to "Which database?":\n- Which database?: Postgres');
    const q = form(QUIZ);
    const m = answerMessage(q, answersOf(q, [{ choice: [0, 2], text: "" }, { choice: [], text: "12" }]));
    expect(m).toBe('Answers to "Primes":\n- Which are prime?: 2; 5 (right)\n- Name a prime above 10: 12 (wrong)');
  });
  it("reads back what it said, inside a longer message too", () => {
    const a = form(ASK);
    const back = readAnswers(a, "first this\n\n" + answerMessage(a, answersOf(a, [{ choice: [2], text: "Duck; DB" }])));
    expect(back?.[0]).toMatchObject({ choice: [2], text: "Duck; DB" });
    const q = form(QUIZ);
    const qa = readAnswers(q, answerMessage(q, answersOf(q, [{ choice: [0, 2], text: "" }, { choice: [], text: "13" }])));
    expect(qa?.map((x) => [x.choice, x.text, x.correct])).toEqual([
      [[0, 2], "", true],
      [[], "13", true],
    ]);
    expect(readAnswers(a, "Answers to something else:\n- x: y")).toBeNull();
  });
  it("takes no answer once the session ended, and still shows one given", () => {
    const ended = (said: string[]): FormHost => ({ ...host(said), send: undefined });
    expect(view(ASK, ended([]))).not.toContain(">Send<");
    expect(view(ASK, ended([]))).toContain("Not answered.");
    expect(view(ASK, ended(['Answers to "Which database?":\n- Which database?: SQLite']))).toContain('<span class="ansA"> · you chose SQLite</span>');
  });
});

describe("answered after a reload", () => {
  it("folds to one line, the answer the following message gave; the form is shown only on a click", () => {
    const said = ["hello", 'Answers to "Which database?":\n- Which database?: Other: DuckDB'];
    const h = view(ASK, host(said));
    expect(h).toContain("mdForm answered");
    expect(h).toContain('<span class="ansQ">Which database?</span><span class="ansA"> · you chose Other: DuckDB</span>');
    expect(h).toContain('aria-expanded="false"');
    expect(h).not.toContain("<form");
    expect(h).not.toContain(">Send<");
  });
  it("says a quiz's answers right and wrong on its line, once answered", () => {
    const q = form(QUIZ);
    const said = [answerMessage(q, answersOf(q, [{ choice: [0, 2], text: "" }, { choice: [], text: "12" }]))];
    const h = view(QUIZ, host(said));
    expect(h).toContain("you chose Which are prime?: 2; 5 (right) · Name a prime above 10: 12 (wrong)");
    expect(h).not.toContain("Two and five"); // the explanation is in the whole form, on a click
  });
  it("reads the log after the message, queued messages last, up to the same form asked again", () => {
    const items: any[] = [
      { kind: "agent", text: ASK },
      { kind: "user", text: "a" },
      { kind: "agent", text: "later " + ASK },
      { kind: "user", text: "b" },
    ];
    const queued: any[] = [{ id: "1", text: "q", atts: [], state: "queued" }];
    expect(saidAfter(items, queued, 0)).toEqual(["a", "b", "q"]);
    expect(saidAfter(items, queued, 0, "Which database?")).toEqual(["a"]);
    expect(formAnswers(form(ASK), ["a", "b"])).toBeNull();
  });
});

describe("Generative Markdown", () => {
  const W = '<state name="" langs={[]} />\n<form onsubmit={send("My answers", { name, langs })}>\n<input bind="name" label="Name" />\n<checkbox bind="langs" value="go">Go</checkbox>\n<button submit>Send</button>\n</form>';
  it("is found by its tags outside code only", () => {
    expect(hasWidgets(W)).toBe(true);
    expect(hasWidgets("```html\n<form>\n</form>\n```")).toBe(false);
    expect(hasWidgets("an <input> in prose")).toBe(false);
    expect(hasWidgets("# Plain\n\ntext")).toBe(false);
  });
  it("draws a widget form with flowdown, beside the desk's code and links", async () => {
    const h = await full(<Markdown text={"See [a](src/a.go:3).\n\n" + W + "\n\n```go\nfunc A() {}\n```"} cwd="/w/p" host="h" />);
    expect(h).toContain("fd-ui-form");
    expect(h).toContain('class="mdFile"');
    expect(h).toMatch(/<span class="mono">go<\/span>/);
  });
  it("lets a send through only when asked, state stay local, and no action but copy", () => {
    expect(decide({ type: "send", reply: "", text: "x" })).toBe("ask");
    expect(decide({ type: "state", reply: "", state: {} })).toBe("allow");
    expect(decide({ type: "action", reply: "", name: "copy", args: ["x"] })).toBe("allow");
    expect(decide({ type: "action", reply: "", name: "open", args: ["https://evil.example"] })).toBe("deny");
    expect(decide({ type: "action", reply: "", name: "fetch", args: [] })).toBe("deny");
    expect(ALLOWED_ACTIONS).toEqual(["copy"]);
  });
  it("sends its text and data as the person's message", () => {
    expect(sendMessage("My answers", { name: "Ann", langs: ["go", "ts"], n: 3 })).toBe("My answers\n- name: Ann\n- langs: go, ts\n- n: 3");
    expect(sendMessage("Just this")).toBe("Just this");
  });
});

describe("fences", () => {
  it("finds the fence still being written at the end", () => {
    expect(tailFence("x\n```ask Q\n- a\n- b")).toEqual({ lang: "ask", body: "- a\n- b" });
    expect(tailFence("x\n```ask Q\n- a\n```\n")).toBeNull();
    expect(growing("```ask Q\n- a\n- b", "ask", "- a\n- b\n")).toBe(true);
    expect(growing("```ask Q\n- a\n- b\n```", "ask", "- a\n- b\n")).toBe(false);
  });
});
