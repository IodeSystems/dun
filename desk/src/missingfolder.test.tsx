// @vitest-environment happy-dom
// A new session's folder that is not there (folders.ts, MissingFolder.tsx;
// Carl 2026-12-28): the picker asks before the start. Missing: "<dir>
// doesn't exist on <host>." with Create directories and start session here (POST /fs/dirs, then
// the start); a file: "… is a file, not a folder.", no create; a host
// without the route: the update and the mkdir line with Copy; a read that
// fails: the host window's failed-read line, and the start goes on. A
// session whose start failed on its folder offers Create directories and retry.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

/** The host's folders: path → "dir" or "file"; what is not here is missing. */
let disk: Map<string, "dir" | "file">;
/** The host is older: POST /fs/dirs is its GET (a 404 for a missing folder). */
let old: boolean;
/** GET /fs/dirs fails so. */
let readFails: number;
let posts: string[];
vi.mock("./net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const json = (j: unknown) => new Response(JSON.stringify(j), { status: 200 });
    if (path === "/h/box/host/sandboxes") return new Response("not here", { status: 404 });
    if (path.startsWith("/h/box/fs/dirs?path=")) {
      const p = decodeURIComponent(path.slice("/h/box/fs/dirs?path=".length));
      if (init?.method === "POST" && !old) {
        posts.push(p);
        if (disk.get(p) === "file") return new Response(`${p} is a file, not a folder.`, { status: 409 });
        disk.set(p, "dir");
        return json({ path: p, made: true });
      }
      if (readFails) return new Response("bad gateway", { status: readFails });
      const at = disk.get(p);
      if (at === "file") return new Response(`${p} is a file, not a folder.`, { status: 409 });
      if (at === "dir") return json({ entries: [], files: 0 });
      return new Response(`lstat ${p}: no such file or directory`, { status: 404 });
    }
    return new Response("404 page not found", { status: 404 });
  },
}));

const store = await import("./store");
const picker = await import("./FolderPicker");
const { readFails: hostReadFails, resetReadFails } = await import("./readfail");
const { FailedOnFolder } = await import("./MissingFolder");
const { mkdirLine, noFolder } = await import("./folders");

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => {});
};
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const ask = () => el.querySelector(".approve");
/** The footer's buttons, left to right. */
const foot = () => [...el.querySelectorAll(".pkFoot button")].map((b) => (b as HTMLButtonElement).textContent + ((b as HTMLButtonElement).disabled ? " (off)" : ""));

beforeEach(() => {
  vi.useFakeTimers();
  disk = new Map([["/Users/c", "dir"]]);
  old = false;
  readFails = 0;
  posts = [];
  resetReadFails();
  store.set({ host: "box", hosts: [{ name: "box", reachable: true, home: "/Users/c", agents: [{ name: "dun", running: true, kind: "dun", default: true }] } as any], sessions: {}, wins: {}, phone: false, conns: {} });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  picker.closePicker();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const openAt = async (cwd: string) => {
  await act(async () => root.render(<picker.FolderPicker />));
  await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd }));
  await flush();
};

describe("New session in a folder that is not there", () => {
  it("asks first: Create directories and start session here makes it, then starts there", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await openAt("/Users/c/work/new");
    expect(el.querySelector(".fileList")!.textContent).toContain("/Users/c/work/new doesn't exist yet. Start session here offers to create it.");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).not.toHaveBeenCalled();
    expect(ask()!.textContent).toContain("/Users/c/work/new doesn't exist on box.");
    expect(ask()!.querySelectorAll("button")).toHaveLength(0); // one Cancel, one primary: the footer's
    expect(foot()).toEqual(["Mark as project", "Cancel", "Create directories and start session here"]);
    expect(el.querySelector(".fileList")!.textContent).not.toContain("doesn't exist yet"); // the question says it
    await act(async () => button("Create directories and start session here")!.click());
    await flush();
    expect(posts).toEqual(["/Users/c/work/new"]);
    expect(start).toHaveBeenCalledWith("box", "dun", "/Users/c/work/new", "new", undefined);
  });

  it("Cancel closes the picker and makes nothing", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await openAt("/Users/c/work");
    await act(async () => button("Start session here")!.click());
    await flush();
    await act(async () => button("Cancel")!.click());
    expect(picker.pickerOpen()).toBe(false);
    expect(posts).toEqual([]);
    expect(start).not.toHaveBeenCalled();
  });

  it("a folder that is there starts at once", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    disk.set("/Users/c/src", "dir");
    await openAt("/Users/c/src");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(ask()).toBeNull();
    expect(start).toHaveBeenCalledWith("box", "dun", "/Users/c/src", "new", undefined);
  });

  it("a file there says so, with no create", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    disk.set("/Users/c/notes", "file");
    await openAt("/Users/c/notes");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(ask()!.textContent).toContain("/Users/c/notes is a file, not a folder.");
    expect(ask()!.querySelectorAll("button")).toHaveLength(0);
    expect(foot()).toEqual(["Mark as project", "Cancel", "Start session here (off)"]);
    expect(start).not.toHaveBeenCalled();
  });

  it("an older host can't create it: the update and the mkdir line, with Copy", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    const copied: string[] = [];
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (t: string) => void copied.push(t) } });
    old = true;
    await openAt("/Users/c/work");
    await act(async () => button("Start session here")!.click());
    await flush();
    await act(async () => button("Create directories and start session here")!.click());
    await flush();
    expect(ask()!.textContent).toContain("This host's dun-acp can't create folders; it needs an update.");
    expect(ask()!.textContent).toContain("Or run:");
    expect(ask()!.querySelector("pre")!.textContent).toBe("mkdir -p /Users/c/work");
    await act(async () => el.querySelector<HTMLButtonElement>('button[aria-label="Copy: mkdir -p /Users/c/work"]')!.click());
    await flush();
    expect(copied).toEqual(["mkdir -p /Users/c/work"]);
    expect(start).not.toHaveBeenCalled();
    expect(foot()).toEqual(["Mark as project", "Cancel", "Start session here"]);
    // Still not made: the check keeps the question and its line.
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(ask()!.textContent).toContain("Or run:");
    expect(start).not.toHaveBeenCalled();
    // Made by hand: Start session here checks again and starts.
    disk.set("/Users/c/work", "dir");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "dun", "/Users/c/work", "new", undefined);
  });

  it("a read that fails goes to the host window's line, and the start goes on", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    readFails = 502;
    await openAt("/Users/c/work");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(ask()).toBeNull();
    expect(hostReadFails("box")).toEqual(["Couldn't read folders: 502 from the host"]);
    expect(start).toHaveBeenCalled();
  });

  it("quotes a path that needs it; knows a start's folder error", () => {
    expect(mkdirLine("/Users/c/my work")).toBe("mkdir -p '/Users/c/my work'");
    expect(mkdirLine("/Users/c/it's")).toBe(`mkdir -p '/Users/c/it'\\''s'`);
    expect(noFolder("cwd is not a directory")).toBe(true);
    expect(noFolder("dund did not answer")).toBe(false);
  });
});

describe("A session whose start failed on its folder", () => {
  it("says it doesn't exist, with Create directories and retry", async () => {
    const retry = vi.fn();
    await act(async () =>
      root.render(
        <FailedOnFolder host="box" cwd="/Users/c/work" onRetry={retry}>
          The agent did not start: cwd is not a directory
        </FailedOnFolder>,
      ),
    );
    await flush();
    expect(el.textContent).toContain("/Users/c/work doesn't exist on box.");
    expect(el.textContent).not.toContain("cwd is not a directory");
    await act(async () => button("Create directories and retry")!.click());
    await flush();
    expect(posts).toEqual(["/Users/c/work"]);
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it("a folder that is there again keeps the start's own line", async () => {
    disk.set("/Users/c/work", "dir");
    await act(async () =>
      root.render(
        <FailedOnFolder host="box" cwd="/Users/c/work" onRetry={() => {}}>
          The agent did not start: cwd is not a directory
        </FailedOnFolder>,
      ),
    );
    await flush();
    expect(el.textContent).toBe("The agent did not start: cwd is not a directory");
  });
});
