// dund's word on a config edit (session_info_update's _meta "dun/config";
// docs/sessions-and-dund.md "Config edits"): a quiet line while the session
// waits to restart, a line in the conversation once it restarted, and the
// error of a file that does not parse.
import { describe, expect, it } from "vitest";
import { applyUpdate, cfgReloadStatus, newSession } from "./session";

const cfg = (m: object) => ({ sessionUpdate: "session_info_update", _meta: { "dun/config": m } });

describe("config edits", () => {
  it("says a session waits for its idle, then a line once it restarted", () => {
    let s = newSession("s1", "dun", "/w");
    expect(cfgReloadStatus(s)).toBeUndefined();
    s = applyUpdate(s, cfg({ waiting: true }));
    expect(cfgReloadStatus(s)).toBe("config changed · restarts when idle");
    expect(s.items).toEqual([]);
    s = applyUpdate(s, cfg({ restarted: true }));
    expect(cfgReloadStatus(s)).toBeUndefined();
    expect(s.items).toEqual([{ kind: "note", text: "Restarted on the config change." }]);
    // A title update alone leaves it as it was.
    s = applyUpdate(applyUpdate(s, cfg({ waiting: true })), { sessionUpdate: "session_info_update", title: "t" });
    expect(cfgReloadStatus(s)).toBe("config changed · restarts when idle");
  });

  it("says a session a question holds restarts after the answer (Carl 2026-12-18)", () => {
    let s = applyUpdate(newSession("s1", "dun", "/w"), cfg({ waiting: true, asking: true }));
    expect(cfgReloadStatus(s)).toBe("config changed · restarts after your answer");
    s = applyUpdate(s, cfg({ restarted: true }));
    expect(cfgReloadStatus(s)).toBeUndefined();
    expect(s.items).toEqual([{ kind: "note", text: "Restarted on the config change." }]);
  });

  it("says a file that does not parse, until dund says it is fixed", () => {
    let s = applyUpdate(newSession("s1", "dun", "/w"), cfg({ waiting: true }));
    const error = "/h/config.json does not parse: invalid character '}'; sessions keep their config";
    s = applyUpdate(s, cfg({ error }));
    expect(cfgReloadStatus(s)).toBe(error);
    s = applyUpdate(s, cfg({}));
    expect(cfgReloadStatus(s)).toBeUndefined();
    expect(s.items).toEqual([]);
  });
});
