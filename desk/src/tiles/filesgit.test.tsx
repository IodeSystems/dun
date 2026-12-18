// @vitest-environment happy-dom
// Git in the files window (FilesTile.tsx, files.ts): the branch line, a
// signal per changed entry, the changed files, a changed file's diff and a
// file's blame, all from the gateway's read-only git routes.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DirGit } from "../editor/open";
import { noteFileChange } from "../editor/state";
import { blameRuns, branchLine, branchTitle, diffRows, gitMarks, gitSignal } from "./files";
import { FilesTile } from "./FilesTile";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const repo = (over: Partial<DirGit> = {}): DirGit => ({ branch: "main", root: "/w/proj", dir: "", changed: [], ...over });

describe("a change's signal", () => {
  it("says staged, not staged, part staged, untracked and conflicts", () => {
    expect(gitSignal(" M")).toEqual({ mark: "M", kind: "changed", title: "modified, not staged" });
    expect(gitSignal("M ")).toEqual({ mark: "M", kind: "staged", title: "modified, staged" });
    expect(gitSignal("A ")).toMatchObject({ mark: "A", kind: "staged" });
    expect(gitSignal("MM")).toEqual({ mark: "M", kind: "changed", title: "modified, part staged (modified)" });
    expect(gitSignal(" D")).toMatchObject({ mark: "D", kind: "changed" });
    expect(gitSignal("R ")).toMatchObject({ mark: "R", kind: "staged", title: "renamed, staged" });
    expect(gitSignal("??")).toEqual({ mark: "?", kind: "new", title: "untracked" });
    for (const s of ["UU", "AA", "DD", "AU", "UD"]) expect(gitSignal(s).kind).toBe("conflict");
  });
  it("marks the browsed folder's own entries, a folder by what is under it", () => {
    const git = repo({
      dir: "src",
      changed: [
        { path: "src/a.go", status: " M" },
        { path: "src/lib/x.go", status: "??" },
        { path: "src/lib/y.go", status: "M " },
        { path: "src/lib/deep/z.go", status: " M" },
        { path: "README.md", status: " M" }, // not in src
        { path: "srcfoo/b.go", status: " M" }, // not src's either
      ],
    });
    const m = gitMarks(git);
    expect([...m.keys()].sort()).toEqual(["a.go", "lib"]);
    expect(m.get("a.go")?.mark).toBe("M");
    expect(m.get("lib")).toEqual({ mark: "•", kind: "changed", title: "3 changed inside" });
    expect(gitMarks(repo({ changed: [{ path: "README.md", status: "??" }] })).get("README.md")?.kind).toBe("new");
  });
  it("names the branch, ahead and behind", () => {
    expect(branchLine(repo())).toBe("main");
    expect(branchLine(repo({ branch: "", upstream: "origin/main" }))).toBe("detached");
    expect(branchLine(repo({ upstream: "origin/main", ahead: 2, behind: 1 }))).toBe("main ↑2 ↓1");
    expect(branchTitle(repo({ upstream: "origin/main", ahead: 2 }))).toBe("On main, 2 ahead of origin/main as last fetched");
    expect(branchTitle(repo({ upstream: "origin/main" }))).toBe("On main, even with origin/main as last fetched");
    expect(branchTitle(repo())).toBe("On main, no upstream");
  });
});

describe("a diff and a blame", () => {
  it("reads a unified diff into numbered rows, a gap per hunk", () => {
    const d = ["diff --git a/a.txt b/a.txt", "index 1..2 100644", "--- a/a.txt", "+++ b/a.txt", "@@ -1,3 +1,4 @@ func f()", " one", "-two", "+TWO", " three", "+four", "\\ No newline at end of file", ""].join("\n");
    expect(diffRows(d)).toEqual([
      { kind: "gap", text: "line 1 func f()" },
      { kind: " ", text: "one", oldNo: 1, newNo: 1 },
      { kind: "-", text: "two", oldNo: 2 },
      { kind: "+", text: "TWO", newNo: 2 },
      { kind: " ", text: "three", oldNo: 3, newNo: 3 },
      { kind: "+", text: "four", newNo: 4 },
    ]);
    expect(diffRows("")).toEqual([]);
    expect(diffRows("diff --git a/b b/b\nBinary files a/b and b/b differ\n")).toEqual([]);
  });
  it("shows a commit once per run of its lines", () => {
    const l = (line: number, commit: string) => ({ line, commit, author: "a", summary: "s", text: "" });
    expect(blameRuns([l(1, "aa"), l(2, "aa"), l(3, "bb"), l(4, "aa")]).map((x) => x.first)).toEqual([true, false, true, true]);
  });
});

describe("the files window in a repository", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });

  function gateway(git: DirGit | undefined) {
    const asked: string[] = [];
    vi.stubGlobal("fetch", async (u: string) => {
      const url = new URL(String(u), "http://desk/");
      asked.push(url.pathname.replace(/^\/h\/box\/fs\//, "") + url.search);
      const path = url.searchParams.get("path");
      const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { "Content-Type": "application/json" } });
      if (url.pathname.endsWith("/list"))
        return json({
          path,
          entries: [
            { name: "a.txt", dir: false, size: 4 },
            { name: "kept.txt", dir: false, size: 2 },
            { name: "sub", dir: true },
          ],
          git,
        });
      if (url.pathname.endsWith("/diff")) return json({ path, diff: "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-one\n+ONE\n" });
      if (url.pathname.endsWith("/blame"))
        return json({
          path,
          lines: [
            { line: 1, commit: "a".repeat(40), author: "Ada Dev", summary: "second", text: "k" },
            { line: 2, commit: "0".repeat(40), author: "Not Committed Yet", summary: "", text: "j" },
          ],
        });
      return new Response("not found", { status: 404 });
    });
    return asked;
  }

  async function mount() {
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () => root.render(<FilesTile win={{ id: "f1", kind: "files", host: "box", root: "/w/proj", path: "/w/proj" }} />));
    await vi.waitFor(() => expect(el.querySelector(".frow")).not.toBeNull());
    return { el, root };
  }

  const click = (el: Element | null | undefined) => act(async () => (el as HTMLElement).click());
  const button = (el: HTMLElement, text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);

  it("names the branch, marks changed entries, lists the changes and shows a diff", async () => {
    const asked = gateway(repo({ upstream: "origin/main", ahead: 1, changed: [{ path: "a.txt", status: " M" }, { path: "sub/n.txt", status: "??" }] }));
    const { el, root } = await mount();
    expect(asked[0]).toBe("list?path=%2Fw%2Fproj&git=1");
    await vi.waitFor(() => expect(el.querySelector(".fbranch")?.textContent).toBe("main ↑1"));
    const mark = (name: string) => [...el.querySelectorAll(".frow")].find((r) => r.querySelector(".fname")?.textContent?.startsWith(name))?.querySelector(".fgit")?.textContent;
    expect(mark("a.txt")).toBe("M");
    expect(mark("sub")).toBe("•");
    expect(mark("kept.txt")).toBeUndefined();
    // The changed files open only when asked.
    expect(el.querySelectorAll(".fileList .frow").length).toBe(3);
    await click(el.querySelector(".fchanged"));
    expect([...el.querySelectorAll(".fileList .fname")].map((n) => n.textContent)).toEqual(["a.txt", "sub/n.txt"]);
    await click(el.querySelector(".fileList .frow"));
    await vi.waitFor(() => expect(el.querySelectorAll(".drow.add").length).toBe(1));
    expect(asked).toContain("diff?path=%2Fw%2Fproj%2Fa.txt");
    expect(el.querySelector(".drow.add .dtext")?.textContent).toBe("ONE");
    expect(el.querySelector(".drow.del .dtext")?.textContent).toBe("one");
    // Blame from the diff, then back to the changes.
    await click(button(el, "Blame"));
    await vi.waitFor(() => expect(el.querySelectorAll(".brow").length).toBe(2));
    expect(el.querySelector(".brow .bwho")?.textContent).toBe("aaaaaaaa Ada Dev · second");
    expect(el.querySelectorAll(".brow .bwho")[1].textContent).toBe("not committed");
    await click(el.querySelector('[aria-label="Back"]'));
    expect([...el.querySelectorAll(".fileList .fname")].map((n) => n.textContent)).toEqual(["a.txt", "sub/n.txt"]);
    root.unmount();
  });

  it("opens an unchanged file's blame from its context menu", async () => {
    const asked = gateway(repo({ changed: [{ path: "a.txt", status: " M" }] }));
    const { el, root } = await mount();
    await vi.waitFor(() => expect(el.querySelector(".fbranch")).not.toBeNull());
    const kept = [...el.querySelectorAll(".frow")].find((r) => r.textContent?.includes("kept.txt"))!;
    await act(async () => void kept.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true })));
    await vi.waitFor(() => expect(el.querySelectorAll(".brow").length).toBe(2));
    expect(asked).toContain("blame?path=%2Fw%2Fproj%2Fkept.txt");
    root.unmount();
  });

  it("reads the git state again when an open file changes", async () => {
    const asked = gateway(repo());
    const { root } = await mount();
    const lists = () => asked.filter((a) => a.startsWith("list?")).length;
    const before = lists();
    await act(async () => noteFileChange());
    await vi.waitFor(() => expect(lists()).toBe(before + 1));
    root.unmount();
  });

  it("outside a repository shows no git at all", async () => {
    gateway(undefined);
    const { el, root } = await mount();
    expect(el.querySelector(".fbranch")).toBeNull();
    expect(el.querySelector(".fchanged")).toBeNull();
    expect(el.querySelector(".fgit")).toBeNull();
    const row = el.querySelector(".frow:not(.dir)")!;
    const ev = new MouseEvent("contextmenu", { bubbles: true, cancelable: true });
    await act(async () => void row.dispatchEvent(ev));
    expect(ev.defaultPrevented).toBe(false); // the browser's own menu
    root.unmount();
  });
});
