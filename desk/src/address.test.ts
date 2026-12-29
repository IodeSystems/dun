// The address parser against the vectors proto.ParseAddress is tested on
// (proto/testdata/address.json): the two parsers cannot drift.

import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { formatAddress, parseAddress, proseAddress, subOf } from "./address";

type Vector = { in: string; want?: Partial<{ kind: string; id: string; step: string; host: string; depth: number; depsDepth: number }>; string?: string; err?: boolean };
const vectors: Vector[] = JSON.parse(readFileSync(join(__dirname, "../../proto/testdata/address.json"), "utf8")).vectors;

describe("parseAddress, proto's vectors", () => {
  it("has vectors", () => expect(vectors.length).toBeGreaterThan(10));
  for (const v of vectors) {
    it(JSON.stringify(v.in), () => {
      if (v.err) {
        expect(() => parseAddress(v.in)).toThrow();
        return;
      }
      const a = parseAddress(v.in);
      expect(a).toEqual({ kind: "", id: "", step: "", host: "", depth: 0, depsDepth: 0, ...v.want });
      expect(formatAddress(a)).toBe(v.string);
      expect(parseAddress(formatAddress(a))).toEqual(a);
    });
  }
});

describe("proseAddress", () => {
  it("takes an ask and a step of a dund session", () => {
    expect(proseAddress("ya3")?.id).toBe("ya3");
    expect(proseAddress("ask:pa67")?.kind).toBe("ask");
    expect(proseAddress("20261217-150405#3")).toMatchObject({ id: "20261217-150405", step: "3" });
    expect(proseAddress("20261223-101502-k3x9qa7m.2#1@hz")).toMatchObject({ id: "20261223-101502-k3x9qa7m.2", step: "1", host: "hz" });
  });
  it("leaves prose alone", () => {
    for (const w of ["issue#3", "C#", "20261217-150405", "yay3", "ya0", "pa", "foo:bar", "ya3?depth=1"]) expect(proseAddress(w)).toBeUndefined();
  });
});

it("subOf, the one shape read", () => {
  expect(subOf("3.5")).toEqual({ parent: "3", sub: 5 });
  expect(subOf("20261217-010203.12")).toEqual({ parent: "20261217-010203", sub: 12 });
  expect(subOf("3")).toBeUndefined();
  expect(subOf("d1.0")).toBeUndefined();
  expect(subOf("x.1.2")).toBeUndefined();
});
