// @vitest-environment node
// The guard against a desk that an older host refuses (docs/dun-acp.md
// "The desk against an older host"; Carl 2026-12-29: "Cannot query field
// "check" on type "dun_SelfStatus""). Every document is checked against
// each internal/acpgw/api.graphql from skew.ts PIN to now, read with git
// (no network; a shallow clone fails here: git fetch --unshallow). Against
// each, an op is valid as it is, or its older.ts document is, or the host
// lacks the op's own field and the op takes its fallback. Any field a
// schema lacks must be in OPTIONAL, and every OPTIONAL entry must be
// lacked by some schema.

import { buildSchema, Kind, parse, TypeInfo, validate, visit, visitWithTypeInfo, type DocumentNode, type GraphQLSchema, type OperationDefinitionNode, type SelectionSetNode } from "graphql";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { OLDER } from "./older";
import { deskOps, fieldsOf, OPTIONAL, ownPath, PIN } from "./skew";

const src = fileURLToPath(new URL("../", import.meta.url));
const repo = fileURLToPath(new URL("../../../", import.meta.url));
const schemaPath = "internal/acpgw/api.graphql";

function git(...args: string[]): string {
  try {
    return execFileSync("git", args, { cwd: repo, encoding: "utf8", maxBuffer: 64 << 20 });
  } catch (e) {
    throw new Error(`git ${args.join(" ")} failed (a shallow clone? git fetch --unshallow): ${e}`);
  }
}

/** Each schema a host may serve: PIN's, each commit's since that changed it, and the working tree's. */
const window: [string, GraphQLSchema][] = [
  ...[PIN, ...git("rev-list", "--reverse", `${PIN}..HEAD`, "--", schemaPath).split("\n").filter(Boolean)].map(
    (c) => [c.slice(0, 8), buildSchema(git("show", `${c}:${schemaPath}`))] as [string, GraphQLSchema],
  ),
  ["the working tree", buildSchema(readFileSync(repo + schemaPath, "utf8"))],
];
const current = window[window.length - 1][1];
const ops = deskOps(src);

/** doc with each fragment spread as an inline fragment, so one walk types every field where it is used. */
function inlined(doc: DocumentNode): OperationDefinitionNode {
  const frags = new Map(doc.definitions.flatMap((d) => (d.kind === Kind.FRAGMENT_DEFINITION ? [[d.name.value, d]] : [])));
  const inline = (s: SelectionSetNode): SelectionSetNode =>
    visit(s, {
      FragmentSpread(n) {
        const f = frags.get(n.name.value)!;
        return { kind: Kind.INLINE_FRAGMENT, typeCondition: f.typeCondition, selectionSet: inline(f.selectionSet) };
      },
    });
  const op = doc.definitions.find((d) => d.kind === Kind.OPERATION_DEFINITION) as OperationDefinitionNode;
  return { ...op, selectionSet: inline(op.selectionSet) };
}

/** The fields doc selects that old lacks, "<type>.<field>": the first on each path (what is under one is moot). */
function lacked(old: GraphQLSchema, doc: DocumentNode): Set<string> {
  const ti = new TypeInfo(current);
  const out = new Set<string>();
  visit(
    inlined(doc),
    visitWithTypeInfo(ti, {
      Field(n) {
        const p = ti.getParentType();
        if (!p) return;
        const t = old.getType(p.name);
        const fields = t && "getFields" in t ? (t.getFields() as Record<string, unknown>) : undefined;
        if (!fields || !(n.name.value in fields)) {
          out.add(`${p.name}.${n.name.value}`);
          return false;
        }
      },
    }),
  );
  return out;
}

/** The op's own fields as "<type>.<field>". */
function ownKeys(doc: DocumentNode): Set<string> {
  const own = ownPath(doc);
  const ti = new TypeInfo(current);
  const out = new Set<string>();
  visit(
    doc,
    visitWithTypeInfo(ti, {
      Field(n) {
        const p = ti.getParentType();
        if (p && own.has(n)) out.add(`${p.name}.${n.name.value}`);
      },
    }),
  );
  return out;
}

describe("every desk document against each schema from PIN to now", () => {
  it.each(window.map(([c, s]) => [c, s] as const))("%s", (commit, old) => {
    const problems: string[] = [];
    for (const [name, doc] of ops) {
      if (validate(old, doc).length === 0) continue;
      const missing = lacked(old, doc);
      const unlisted = [...missing].filter((f) => !(f in OPTIONAL));
      if (unlisted.length) {
        problems.push(`${name}: ${commit} lacks ${unlisted.join(", ")}: list each in skew.ts OPTIONAL with what the desk does without it`);
        continue;
      }
      const older = OLDER[name];
      if (older && validate(old, parse(older)).length === 0) continue;
      const own = ownKeys(doc);
      if ([...missing].some((f) => own.has(f))) continue; // no such op there: its fallback
      const errs = validate(old, older ? parse(older) : doc).map((e) => e.message);
      problems.push(`${name}: ${commit} refuses ${older ? "its older document" : "it, and it has no older document"}: ${errs.join("; ")}`);
    }
    expect(problems).toEqual([]);
  });

  it("lists only fields the desk selects that some schema from PIN lacks", () => {
    const selected = new Set<string>();
    for (const [, doc] of ops) for (const f of fieldsOf(current, doc)) selected.add(f);
    const has = (s: GraphQLSchema, k: string) => {
      const [type, field] = k.split(".");
      const t = s.getType(type);
      return !!t && "getFields" in t && field in (t.getFields() as Record<string, unknown>);
    };
    const stale = Object.keys(OPTIONAL).filter((k) => !selected.has(k) || window.every(([, s]) => has(s, k)));
    expect(stale, "no document selects these, or every schema from PIN has them: drop them from skew.ts OPTIONAL and make older.ts again").toEqual([]);
  });
});
