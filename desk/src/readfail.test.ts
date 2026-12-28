// A host's failed reads (readfail.ts): the words for each failure, one
// line per kind, cleared when that kind's next read works.

import { afterEach, describe, expect, it } from "vitest";
import { GqlError, NoAPI, hostVersions, resetGql } from "./gql/client";
import { failWords, readFailed, readFails, readWorked, resetReadFails } from "./readfail";
import { NO_ANSWER } from "./updates";

afterEach(() => {
  resetReadFails();
  resetGql();
});

describe("failed reads", () => {
  it("says why in plain words", () => {
    expect(failWords(new GqlError("GET", 405), "v0.26.0-rc.2.dev.682.gabc1234")).toBe("this host is on v0.26.0-rc.2.dev.682 and needs an update");
    expect(failWords(new GqlError("404 page not found", 404), "v0.24.2")).toBe("this host is on v0.24.2 and needs an update");
    expect(failWords(new NoAPI("box"))).toBe("this host's dun-acp is older and needs an update");
    expect(failWords(new GqlError("bad gateway", 502))).toBe("502 from the host");
    expect(failWords(new TypeError("Failed to fetch"))).toBe("no answer from the host");
    expect(failWords(new Error(NO_ANSWER))).toBe("no answer from the host");
    expect(failWords(new GqlError("the answer has no data"))).toBe("the answer has no data");
  });
  it("keeps one line per kind, in order, with the host's version, until that kind works", () => {
    hostVersions([{ name: "mac", version: "v0.24.2" }]);
    readFailed("mac", "files", new GqlError("", 502));
    readFailed("mac", "updates", new GqlError("GET", 405));
    readFailed("mac", "updates", new GqlError("GET", 405));
    expect(readFails("mac")).toEqual(["Couldn't read updates: this host is on v0.24.2 and needs an update", "Couldn't read files: 502 from the host"]);
    expect(readFails("box")).toEqual([]);
    readWorked("mac", "updates");
    expect(readFails("mac")).toEqual(["Couldn't read files: 502 from the host"]);
  });
});
