import { describe, expect, it } from "vitest";
import type { Logged } from "../recent";
import { toAsk, toPlan } from "../plans/plans";
import { closedLine } from "../plans/ProposalEdits";
import { toYourAsk } from "../yourasks/yourasks";
import { addedItem, artifactsOf, asksOf, childParent, countsOf, focusOf, fromText, groupOf, needsText, railOf, type Context, type Input } from "./model";

const H = "laptop";
const greet: Context = { host: H, path: "/home/sam/greet", title: "greet" };
const site: Context = { host: H, path: "/home/sam/site", title: "site" };

const row = (sessionId: string, cwd: string, x: Partial<Logged> = {}): Logged => ({
  host: H,
  agent: "dun",
  sessionId,
  cwd,
  updated: "2026-12-21T10:00:00Z",
  size: 1,
  live: true,
  ...x,
});

const plan = (session: string, cwd: string, steps: any[], x: any = {}) => toPlan(H, { agent: "dun", sessionId: session, session, cwd, goal: x.goal ?? "", closed: 0, total: steps.length, asks: 0, steps, ...x })!;

const input = (x: Partial<Input>): Input => ({ contexts: [greet, site], logged: [], plans: [], asks: [], yours: [], ...x });

describe("the asks", () => {
  it("are root sessions; a hosted sub-agent and a plan owner nest under theirs, whatever folder they run in", () => {
    const as = asksOf(
      input({
        logged: [
          row("r1", greet.path, { title: "Fix the release", prompt: "fix the release for friday" }),
          row("r1.2", greet.path, { parent: "r1", title: "Check the readme", state: "busy" }),
          row("o1", site.path, { spawnedBy: "r1", title: "Write the site notes" }),
          row("r1.3", greet.path, { title: "a held sub-agent (no parent field)" }), // the gateway holds it: its id says its parent
          row("r2", site.path, { title: "Tidy the site" }),
        ],
      }),
    );
    expect(as.map((a) => a.title).sort()).toEqual(["Fix the release", "Tidy the site"]);
    const fix = as.find((a) => a.title === "Fix the release")!;
    expect(fix.tree.map((n) => n.id).sort()).toEqual(["o1", "r1", "r1.2", "r1.3"]);
    expect(fix.context?.path).toBe(greet.path); // the folder it started in, not its owner's
    expect(as.find((a) => a.title === "Tidy the site")!.context?.path).toBe(site.path);
    expect(childParent("abc.4")).toBe("abc");
    expect(childParent("abc")).toBe("");
  });

  it("a plan owner known only from /plans is a descendant too", () => {
    const as = asksOf(
      input({
        logged: [row("r1", greet.path, { title: "Ship" })],
        plans: [plan("o9", site.path, [{ id: "1", title: "Notes", status: "doing" }], { spawnedBy: "r1" })],
      }),
    );
    expect(as).toHaveLength(1);
    expect(as[0].tree.map((n) => n.id)).toEqual(["r1", "o9"]);
    expect(as[0].state).toBe("working"); // its owner's step is doing
  });

  it("derive their state from what exists", () => {
    const steps = (s: string[]) => s.map((status, i) => ({ id: String(i + 1), title: "step " + (i + 1), status }));
    const prop = toAsk(H, { id: "p1", session: "a", agent: "dun", sessionId: "a", cwd: greet.path, step: "2", kind: "approve", question: "Save the note?", artifacts: [{ text: "hi", name: "note.md" }] })!;
    const yours = toYourAsk(H, { id: "y1", session: "e", words: "is it done?", state: "answered" })!;
    const as = asksOf(
      input({
        logged: [
          row("a", greet.path, { title: "A" }),
          row("b", greet.path, { title: "B" }),
          row("c", greet.path, { title: "C", state: "busy" }),
          row("d", greet.path, { title: "D", archived: { reason: "done", at: "2026-12-21T09:00:00Z" } as any }),
          row("e", greet.path, { title: "E" }),
          row("f", greet.path, { title: "F", last: "It is done." }),
          row("g", greet.path, { title: "G" }),
          row("g.1", site.path, { parent: "g", state: "busy" }),
        ],
        plans: [plan("a", greet.path, steps(["done", "blocked"])), plan("b", greet.path, steps(["done", "doing", "todo"]))],
        asks: [prop],
        yours: [yours],
      }),
    );
    const by = Object.fromEntries(as.map((a) => [a.title, a]));
    expect(by.A.state).toBe("needs");
    expect(by.A.need).toBe("approve");
    expect(by.A.signal).toBe("Step 2 of 2 · step 2");
    expect(by.B.state).toBe("working");
    expect(by.B.signal).toBe("Step 2 of 3 · step 2");
    expect(by.C.state).toBe("planning");
    expect(by.D.state).toBe("done");
    expect(by.E.state).toBe("needs");
    expect(by.E.need).toBe("check");
    expect(by.F.state).toBe("done");
    expect(by.F.signal).toBe("It is done.");
    expect(by.G.state).toBe("working"); // a sub-agent runs
    // Needs you first, then working, then done.
    expect(as.map((a) => groupOf(a))).toEqual([...as.map((a) => groupOf(a))].sort((x, y) => ["needs", "working", "done"].indexOf(x) - ["needs", "working", "done"].indexOf(y)));
    expect(focusOf(by.A)).toBe("ask:p1");
    expect(countsOf(as, greet)).toEqual({ needs: 2, working: 3 });
    expect(needsText(1)).toBe("1 needs you");
    expect(needsText(2)).toBe("2 need you");
  });

  it("a withdrawn proposal is one line on its step, never a need", () => {
    const w = toAsk(H, {
      id: "pa1", session: "a", agent: "dun", sessionId: "a", cwd: greet.path, step: "1", kind: "approve", question: "Post it?", status: "withdrawn",
      artifacts: [{ text: "Friday.", name: "post" }],
      edits: [{ id: "pa1", session: "a", step: "1", kind: "withdrawn", version: 1, by: "person", at: "2026-12-22T10:00:00Z", reason: "the team does not need the post" }],
    })!;
    const as = asksOf(input({ logged: [row("a", greet.path, { title: "A" })], plans: [plan("a", greet.path, [{ id: "1", title: "Proposal: post for #team", status: "dropped" }])], closed: [w] }));
    expect(as[0].state).not.toBe("needs");
    expect(as[0].needs).toHaveLength(0);
    const it = as[0].steps[0].items.find((i) => i.kind === "ask")!;
    expect(it.ask?.id).toBe("pa1");
    expect(it.status).toBe("");
    expect(closedLine(it.ask!)).toBe("Withdrawn by you: the team does not need the post");
    // Its plan no longer listed (every step closed): the line is under the ask itself.
    const solo = asksOf(input({ logged: [row("a", greet.path, { title: "A" })], closed: [w] }));
    expect(solo[0].needs).toHaveLength(0);
    expect(solo[0].items.map((i) => i.key)).toEqual(["ask:pa1"]);
  });

  it("a finished plan (the listing's finished) keeps its steps on a done ask", () => {
    const fin = plan("a", greet.path, [{ id: "1", title: "Draft", status: "done", files: ["draft.md"] }, { id: "2", title: "Proposal: post for #team", status: "dropped" }], { finished: true, closed: 2 });
    expect(fin.finished).toBe(true);
    const as = asksOf(input({ logged: [row("a", greet.path, { title: "A", last: "Dropped the post." })], plans: [fin] }));
    expect(as[0].state).toBe("done");
    expect(as[0].needs).toHaveLength(0);
    expect(as[0].steps.map((s) => [s.step.title, s.mark])).toEqual([["Draft", "done"], ["Proposal: post for #team", "dropped"]]);
    expect(as[0].steps[0].items.map((i) => i.title)).toEqual(["draft.md"]);
  });

  it("a descendant waiting on the person makes its ask need them", () => {
    const q = toAsk(H, { id: "q1", session: "o1", agent: "dun", sessionId: "o1", cwd: site.path, step: "1", kind: "clarify", question: "Which page?" })!;
    const as = asksOf(input({ logged: [row("r1", greet.path, { title: "Ship" }), row("o1", site.path, { spawnedBy: "r1" })], asks: [q] }));
    expect(as).toHaveLength(1);
    expect(as[0].state).toBe("needs");
    expect(as[0].need).toBe("answer");
  });

  it("lists the folders in no project as one more context", () => {
    const as = asksOf(input({ logged: [row("x", "/tmp/elsewhere", { title: "X" })] }));
    expect(railOf([greet, site], as, H).map((c) => c.title)).toEqual(["greet", "site", "Other folders"]);
  });
});

describe("a plan step's chain", () => {
  const root = row("r1", greet.path, { title: "Ship friday" });
  const sub = row("r1.2", greet.path, { parent: "r1", title: "Check the readme", state: "busy" });
  const owner = row("o1", site.path, { spawnedBy: "r1", title: "Site notes" });
  const other = row("r2", site.path, { title: "Publish the site" });
  const p = plan("r1", greet.path, [
    { id: "1", title: "Check the readme", status: "doing", owner: "child 2", files: ["README.md"] },
    { id: "2", title: "Write the site notes", status: "todo", needs: ["1"], result: "/home/sam/greet/.dun/2.report.md" },
    { id: "3", title: "Wait for the site", status: "todo", needs: ["2"], xneeds: [{ plan: "r2", step: "1", title: "Publish the site", state: "waiting" }] },
  ], { tracked: [{ step: "2", title: "Site notes", status: "doing", worker: "o1", workerSession: { agent: "dun", sessionId: "o1", cwd: site.path } }] });
  const p2 = plan("r2", site.path, [{ id: "1", title: "Publish", status: "doing" }]);
  const as = asksOf(input({ logged: [root, sub, owner, other], plans: [p, p2] }));
  const ship = as.find((a) => a.title === "Ship friday")!;

  it("records who runs each step, with its folder when it is not the ask's", () => {
    expect(ship.steps.map((s) => s.runner.label)).toEqual(["sub 2", "owner", "root"]);
    expect(ship.steps[0].runner.folder).toBeUndefined();
    expect(ship.steps[1].runner.folder).toBe(site.path);
    expect(ship.steps.map((s) => s.after)).toEqual(["", "after 1", "after 2"]);
  });

  it("nests what a step spawned, linked and delivered under it, each with how it is discussed", () => {
    const [s1, s2, s3] = ship.steps;
    expect(s1.items.map((i) => [i.kind, i.route, i.made ?? ""])).toEqual([
      ["agent", "chat", ""],
      ["file", "item", "wrote"],
    ]);
    expect(s1.items[0].status).toBe("running");
    expect(s2.items.map((i) => [i.kind, i.route, i.made ?? ""])).toEqual([
      ["owner", "chat", ""],
      ["report", "item", "wrote"],
    ]);
    expect(s2.items[0].folder).toBe(site.path);
    expect(s2.items[1].owner.id).toBe("o1"); // its discussion is its owner's
    expect(s3.items.map((i) => [i.kind, i.route, i.status])).toEqual([["linked", "step", "waiting"]]);
  });

  it("keeps the step each item came from, and the linked ask shows where it is linked from", () => {
    const it = ship.steps[1].items[1];
    expect(fromText(ship, it)).toBe("from Ship friday · step 2");
    const pub = as.find((a) => a.title === "Publish the site")!;
    expect(pub.linkedFrom).toEqual([{ ask: ship.key, title: "Ship friday", step: "3" }]);
    expect(pub.tree.map((n) => n.id)).toEqual(["r2"]); // a linked plan is not a descendant
  });

  // Carl 2026-12-22: "The links and references view is TOO MUCH. Perhaps
  // auto-adding these things is not useful": only what is declared.
  it("titles an ask by its first words while its title is only its folder's name", () => {
    const [a] = asksOf(input({ logged: [row("n1", greet.path, { title: "greet", prompt: "which recipes are missing?" })] }));
    expect(a.title).toBe("which recipes are missing?");
    const [b] = asksOf(input({ logged: [row("n2", greet.path, { title: "greet" })] }));
    expect(b.title).toBe("greet"); // no words yet: the folder's name
  });

  it("lists only what is declared: the plan's files and report, what waits for review, what the person added", () => {
    const solo = asksOf(input({ logged: [row("s", greet.path, { title: "Mockups" })] }))[0];
    expect(solo.items).toEqual([]); // nothing a chat names
    expect(artifactsOf(ship).map((i) => [i.kind, i.ref ?? i.key])).toEqual([
      ["file", "/home/sam/greet/README.md"],
      ["report", "/home/sam/greet/.dun/2.report.md"],
    ]);
    const prop = toAsk(H, { id: "p1", session: "r1", agent: "dun", sessionId: "r1", cwd: greet.path, step: "2", kind: "approve", question: "Save the note?", artifacts: [{ text: "hi", name: "note.md" }] })!;
    const withProp = asksOf(input({ logged: [root], plans: [p], asks: [prop] }))[0];
    const added = addedItem(withProp.root, "/home/sam/greet/docs/design.md");
    const arts = artifactsOf({ ...withProp, items: [added, addedItem(withProp.root, "/home/sam/greet/README.md")] });
    expect(arts.map((i) => [i.kind, i.title])).toEqual([
      ["ask", "Save the note?"], // waits for review: first
      ["file", "README.md"],
      ["report", "report"],
      ["file", "docs/design.md"], // added, in the ask's folder's words; README.md added again is listed once
    ]);
    expect(added).toMatchObject({ route: "item", made: "refers to", step: "", owner: { id: "r1" } });
    expect(addedItem(withProp.root, "https://example.invalid/x").kind).toBe("url");
  });
});
