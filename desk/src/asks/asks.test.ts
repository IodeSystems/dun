// The Asks view's shapes from the host's records (asks/model.ts,
// model/asks.ts): which chats are asks, their trees, states and needs are
// the host's (internal/hostmodel derive_test.go has those rules, ported
// from here); what is tested here is what the desk lays out of them: a
// plan step's chain, the list's groups and counts, the rail, the artifacts.
import { describe, expect, it } from "vitest";
import { closedLine } from "../plans/ProposalEdits";
import { chatRec, planRec, questionRec, asksOfRecs } from "../model/testrecs";
import { addedItem, artifactsOf, countsOf, focusOf, fromText, groupOf, needsText, railOf, type Context } from "./model";

const H = "laptop";
const greet: Context = { host: H, path: "/home/sam/greet", title: "greet" };
const site: Context = { host: H, path: "/home/sam/site", title: "site" };
const ctxs = [greet, site];
const ask = (state: string, tree: string[], x: any = {}) => ({ ask: { state, tree, ...x } });

describe("the asks", () => {
  it("are the host's roots, each with the tree it says, whatever folder each runs in", () => {
    const as = asksOfRecs(ctxs, [
      chatRec("r1", greet.path, { title: "Fix the release", words: "fix the release for friday", ...ask("working", ["r1", "r1.2", "o1"]) }),
      chatRec("r1.2", greet.path, { title: "Check the readme", parent: { id: "r1" }, light: { run: "working" } }),
      chatRec("o1", site.path, { title: "Write the site notes", parent: { id: "r1" }, spawned: true }),
      chatRec("r2", site.path, { title: "Tidy the site", ...ask("done", ["r2"]) }),
    ]);
    expect(as.map((a) => a.title).sort()).toEqual(["Fix the release", "Tidy the site"]);
    const fix = as.find((a) => a.title === "Fix the release")!;
    expect(fix.tree.map((n) => n.id)).toEqual(["r1", "r1.2", "o1"]);
    expect(fix.tree[1].parent).toBe("r1");
    expect(fix.words).toBe("fix the release for friday");
    expect(fix.context?.path).toBe(greet.path); // the folder it started in, not its owner's
    expect(as.find((a) => a.title === "Tidy the site")!.context?.path).toBe(site.path);
  });

  it("are grouped and counted by the host's state, Needs you first", () => {
    const as = asksOfRecs(ctxs, [
      chatRec("a", greet.path, { title: "A", ...ask("needs", ["a"], { need: "approve", needs: ["q:p1"], signal: "Step 2 of 2 · step 2" }) }),
      questionRec({ id: "p1", session: "a", step: "2", kind: "approve", question: "Save the note?", artifacts: [{ text: "hi", name: "note.md" }] }),
      chatRec("b", greet.path, { title: "B", ...ask("working", ["b"]) }),
      chatRec("c", greet.path, { title: "C", ...ask("planning", ["c"]) }),
      chatRec("d", greet.path, { title: "D", ...ask("done", ["d"]) }),
      chatRec("e", greet.path, { title: "E", ...ask("needs", ["e"], { need: "check" }) }),
    ]);
    const by = Object.fromEntries(as.map((a) => [a.title, a]));
    expect(by.A.signal).toBe("Step 2 of 2 · step 2");
    expect(by.A.need).toBe("approve");
    expect(by.C.state).toBe("planning");
    expect(groupOf(by.C)).toBe("working");
    expect(as.map((a) => groupOf(a))).toEqual(["needs", "needs", "working", "working", "done"]);
    expect(focusOf(by.A)).toBe("ask:p1");
    expect(countsOf(as, greet)).toEqual({ needs: 2, working: 2 });
    expect(needsText(1)).toBe("1 needs you");
    expect(needsText(2)).toBe("2 need you");
  });

  it("a withdrawn proposal is one line on its step, never a need", () => {
    const w = { id: "pa1", session: "a", step: "1", kind: "approve", question: "Post it?", status: "withdrawn",
      artifacts: [{ text: "Friday.", name: "post" }],
      edits: [{ id: "pa1", session: "a", step: "1", kind: "withdrawn", version: 1, by: "person", at: "2026-12-22T10:00:00Z", reason: "the team does not need the post" }] };
    const as = asksOfRecs(ctxs, [chatRec("a", greet.path, { title: "A", plan: "plan:a", ...ask("done", ["a"]) }), planRec("a", greet.path, [{ id: "1", title: "Proposal: post for #team", status: "dropped" }]), questionRec(w)]);
    expect(as[0].needs).toHaveLength(0);
    const it = as[0].steps[0].items.find((i) => i.kind === "ask")!;
    expect(it.ask?.id).toBe("pa1");
    expect(it.status).toBe("");
    expect(closedLine(it.ask!)).toBe("Withdrawn by you: the team does not need the post");
    // Its plan no longer listed (every step closed): the line is under the ask itself.
    const solo = asksOfRecs(ctxs, [chatRec("a", greet.path, { title: "A", ...ask("done", ["a"]) }), questionRec(w)]);
    expect(solo[0].needs).toHaveLength(0);
    expect(solo[0].items.map((i) => i.key)).toEqual(["ask:pa1"]);
  });

  it("a question its agent closed is one quiet decided line on its step, never a need", () => {
    const d = { id: "pa2", session: "a", step: "1", kind: "choose", question: "Cards or a list?", status: "decided", account: "cards on wide screens, a list on narrow ones" };
    const as = asksOfRecs(ctxs, [chatRec("a", greet.path, { title: "A", plan: "plan:a", ...ask("done", ["a"]) }), planRec("a", greet.path, [{ id: "1", title: "Pick the layout", status: "done" }]), questionRec(d)]);
    expect(as[0].needs).toHaveLength(0);
    const it = as[0].steps[0].items.find((i) => i.kind === "ask")!;
    expect(it.ask?.status).toBe("decided");
    expect(closedLine(it.ask!)).toBe("Decided: cards on wide screens, a list on narrow ones");
  });

  it("a finished plan keeps its steps on a done ask", () => {
    const as = asksOfRecs(ctxs, [
      chatRec("a", greet.path, { title: "A", last: "Dropped the post.", plan: "plan:a", ...ask("done", ["a"]) }),
      planRec("a", greet.path, [{ id: "1", title: "Draft", status: "done", files: ["draft.md"] }, { id: "2", title: "Proposal: post for #team", status: "dropped" }], { closed: 2 }, true),
    ]);
    expect(as[0].state).toBe("done");
    expect(as[0].steps.map((s) => [s.step.title, s.mark])).toEqual([["Draft", "done"], ["Proposal: post for #team", "dropped"]]);
    expect(as[0].steps[0].items.map((i) => i.title)).toEqual(["draft.md"]);
  });

  it("lists the folders in no project as one more context", () => {
    const as = asksOfRecs(ctxs, [chatRec("x", "/tmp/elsewhere", { title: "X", ...ask("done", ["x"]) })]);
    expect(railOf([greet, site], as, H).map((c) => c.title)).toEqual(["greet", "site", "Other folders"]);
  });
});

describe("a plan step's chain", () => {
  const steps = [
    { id: "1", title: "Check the readme", status: "doing", owner: "child 2", files: ["README.md"] },
    { id: "2", title: "Write the site notes", status: "todo", needs: ["1"], result: "/home/sam/greet/.dun/2.report.md" },
    { id: "3", title: "Wait for the site", status: "todo", needs: ["2"], xneeds: [{ plan: "r2", step: "1", title: "Publish the site", state: "waiting" }] },
  ];
  const recs = [
    chatRec("r1", greet.path, { title: "Ship friday", plan: "plan:r1", ...ask("working", ["r1", "r1.2", "o1"]) }),
    chatRec("r1.2", greet.path, { title: "Check the readme", parent: { id: "r1" }, light: { run: "working" } }),
    chatRec("o1", site.path, { title: "Site notes", parent: { id: "r1" }, spawned: true }),
    chatRec("r2", site.path, { title: "Publish the site", plan: "plan:r2", ...ask("working", ["r2"]) }),
    planRec("r1", greet.path, steps, { tracked: [{ step: "2", title: "Site notes", status: "doing", worker: "o1" }] }),
    planRec("r2", site.path, [{ id: "1", title: "Publish", status: "doing" }]),
  ];
  const as = asksOfRecs(ctxs, recs);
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

  it("leaves a spawned child a step names to its step: no Started here line", () => {
    expect(ship.children).toEqual([]);
  });

  it("keeps the step each item came from, and the linked ask shows where it is linked from", () => {
    const it = ship.steps[1].items[1];
    expect(fromText(ship, it)).toBe("from Ship friday · step 2");
    const pub = as.find((a) => a.title === "Publish the site")!;
    expect(pub.linkedFrom).toEqual([{ ask: ship.key, title: "Ship friday", step: "3" }]);
    expect(pub.tree.map((n) => n.id)).toEqual(["r2"]); // a linked plan is not a descendant
  });

  it("lists only what is declared: the plan's files and report, what waits for review, what the person added", () => {
    const solo = asksOfRecs(ctxs, [chatRec("s", greet.path, { title: "Mockups", ...ask("done", ["s"]) })])[0];
    expect(solo.items).toEqual([]); // nothing a chat names
    expect(artifactsOf(ship).map((i) => [i.kind, i.ref ?? i.key])).toEqual([
      ["file", "/home/sam/greet/README.md"],
      ["report", "/home/sam/greet/.dun/2.report.md"],
    ]);
    const prop = questionRec({ id: "p1", session: "r1", step: "2", kind: "approve", question: "Save the note?", artifacts: [{ text: "hi", name: "note.md" }] });
    const withProp = asksOfRecs(ctxs, [chatRec("r1", greet.path, { title: "Ship friday", plan: "plan:r1", ...ask("needs", ["r1"], { needs: ["q:p1"] }) }), recs[4], prop])[0];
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

// A stream an ask started in another folder (dun_subproject: the gateway
// recorded its starter; docs/notes/stream-children.md, phase a): in the
// ask's tree, named by no step, so the ask's panel lists it under Started
// here, with its folder and how it stands; a chat with no starter is an
// ask of its own, as before.
describe("a stream the ask started that no step names", () => {
  const api = "/home/sam/greet/api/fix-login";
  const as = asksOfRecs(ctxs, [
    chatRec("r1", greet.path, { title: "Fix the login bug", ...ask("working", ["r1", "r1.2", "s1"]) }),
    chatRec("r1.2", greet.path, { title: "Check the readme", parent: { id: "r1" } }),
    chatRec("s1", api, { title: "fix-login", parent: { id: "r1" }, spawned: true, light: { run: "working" } }),
    chatRec("p1", api, { title: "The person's own", ...ask("working", ["p1"]) }),
  ]);
  const fix = as.find((a) => a.title === "Fix the login bug")!;

  it("is a line of its ask's, opening its chat, and no ask of its own", () => {
    expect(fix.children!.map((i) => [i.title, i.route, i.folder, i.node?.id])).toEqual([["fix-login", "chat", api, "s1"]]);
    expect(as.map((a) => a.title).sort()).toEqual(["Fix the login bug", "The person's own"]);
    expect(as.find((a) => a.title === "The person's own")!.children).toEqual([]);
  });
});
