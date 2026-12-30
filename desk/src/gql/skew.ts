// The desk against an older host's /api/ (docs/dun-acp.md "The desk
// against an older host"). Read by the tests only: gen.test.ts makes
// older.ts from OPTIONAL, skew.test.ts checks every document against each
// schema from PIN to now. Not in the bundle.

import { Kind, TypeInfo, parse, print, visit, visitWithTypeInfo, type DocumentNode, type FieldNode, type FragmentDefinitionNode, type GraphQLSchema, type OperationDefinitionNode } from "graphql";
import { readdirSync, readFileSync } from "node:fs";

/**
 * The oldest internal/acpgw/api.graphql the desk must serve: a commit or a
 * tag, read with git show at test time. bde95865 is the first commit with
 * /api/ (2026-12-27); unstable builds from it on are in the field. No
 * release has /api/ yet (v0.25.0, v0.26.0-rc.1 and rc.2 predate it): a
 * host on one answers 404 and takes the old routes (client.ts NoAPI).
 *
 * Moves forward: once the oldest release the desk serves (the last
 * released minor's .0) carries api.graphql, PIN becomes that tag. Then
 * every OPTIONAL entry that tag's schema has is stale, and skew.test.ts
 * fails until it is removed and older.ts made again.
 */
export const PIN = "bde95865";

/**
 * Each field some schema from PIN on lacks, "<type>.<field>", and what the
 * desk does without it. older.ts drops these from every document; an op
 * whose own field is listed has no older document: the client's NoAPI
 * sends it to its old route (client.ts orOld), a subscription to ACP's
 * pushes (model/live.ts).
 */
export const OPTIONAL: Record<string, string> = {
  "Mutation.dun": "every mutation: its old route (orOld); the first /api/ had none",
  "DunV1MutationNamespace.approveTrust": "its old route (orOld)",
  "DunV1MutationNamespace.askTrust": "its old route (orOld)",
  "DunV1MutationNamespace.blessProvider": "its old route (orOld)",
  "DunV1MutationNamespace.denyTrust": "its old route (orOld)",
  "DunV1MutationNamespace.editLivingScript": "its old route (orOld)",
  "DunV1MutationNamespace.editModel": "its old route (orOld)",
  "DunV1MutationNamespace.followAgent": "its old route (orOld)",
  "DunV1MutationNamespace.hideAgent": "its old route (orOld)",
  "DunV1MutationNamespace.installDun": "its old route (orOld)",
  "DunV1MutationNamespace.markProject": "its old route (orOld)",
  "DunV1MutationNamespace.newSubproject": "its old route (orOld)",
  "DunV1MutationNamespace.pauseLiving": "its old route (orOld)",
  "DunV1MutationNamespace.pokeLiving": "its old route (orOld)",
  "DunV1MutationNamespace.refreshAgents": "its old route (orOld)",
  "DunV1MutationNamespace.resolveRefs": "its old route (orOld)",
  "DunV1MutationNamespace.reverseDecision": "none: a host before it keeps no decisions, so the desk lists none to reverse (gql's Lacks, said under the row)",
  "DunV1MutationNamespace.rollbackSelf": "its old route (orOld)",
  "DunV1MutationNamespace.setDefaultAgent": "its old route (orOld)",
  "DunV1MutationNamespace.setMCPGlobal": "its old route (orOld)",
  "DunV1MutationNamespace.setMCPProject": "its old route (orOld)",
  "DunV1MutationNamespace.setMCPSession": "its old route (orOld)",
  "DunV1MutationNamespace.setNudge": "its old route (orOld)",
  "DunV1MutationNamespace.setProjectStatus": "its old route (orOld)",
  "DunV1MutationNamespace.setupModel": "its old route (orOld)",
  "DunV1MutationNamespace.stopShare": "its old route (orOld)",
  "DunV1MutationNamespace.subscribePush": "its old route (orOld)",
  "DunV1MutationNamespace.unmarkProject": "its old route (orOld)",
  "DunV1MutationNamespace.unsubscribePush": "its old route (orOld)",
  "DunV1MutationNamespace.upgradeHost": "its old route (orOld)",
  "DunV1MutationNamespace.useShare": "its old route (orOld)",
  "DunV1MutationNamespace.writeLivingRaw": "its old route (orOld)",
  "DunV1QueryNamespace.downstream": "its old route (orOld)",
  "DunV1QueryNamespace.modelCheck": "its old route (orOld)",
  "DunV1QueryNamespace.nudges": "its old route (orOld)",
  "DunV1QueryNamespace.setup": "its old route (orOld)",
  "DunV1QueryNamespace.updates": "its old route (orOld)",
  "DunV1QueryNamespace.usageChat": "its old route (orOld)",
  "DunV1QueryNamespace.usagePeriod": "its old route (orOld)",
  "DunV1QueryNamespace.usageRun": "its old route (orOld)",
  "DunV1QueryNamespace.usageSession": "its old route (orOld)",
  "DunV1QueryNamespace.usageSpend": "its old route (orOld)",
  "Subscription.dun_v1_modelDeltas": "ACP's pushes (model/live.ts)",
  "Subscription.dun_v1_trustEvents": "ACP's pushes (model/live.ts)",
  "dun_ModelAnswer.sidebar": "the side bar from ACP's pushes, asked for while the model lacks sidebar (model/live.ts)",
  "dun_RunView.fingerprint": "no request code shown or sent (tiles/hostsec.ts)",
  "dun_RunView.fresh": "no request code sent (tiles/hostsec.ts)",
  "dun_SelfStatus.check": "no check line on dun-acp's row; no Roll back (tiles/Updates.tsx)",
  "dun_SelfStatus.canRollback": "no Roll back (tiles/Updates.tsx)",
  "dun_SelfStatus.rollbackWhy": "no \"Can't roll back\" line (tiles/Updates.tsx)",
};

/** The desk's documents (src/**\/*.graphql): each op with the fragments it spreads, by op name. */
export function deskOps(src: string): Map<string, DocumentNode> {
  const files = (readdirSync(src, { recursive: true }) as string[]).filter((f) => f.endsWith(".graphql")).sort();
  const defs = files.flatMap((f) => parse(readFileSync(src + f, "utf8")).definitions);
  const frags = new Map<string, FragmentDefinitionNode>();
  for (const d of defs) if (d.kind === Kind.FRAGMENT_DEFINITION) frags.set(d.name.value, d);
  const out = new Map<string, DocumentNode>();
  for (const d of defs) {
    if (d.kind !== Kind.OPERATION_DEFINITION || !d.name) continue;
    const used: string[] = [];
    const walk = (n: OperationDefinitionNode | FragmentDefinitionNode) =>
      visit(n, {
        FragmentSpread(s) {
          if (used.includes(s.name.value)) return;
          used.push(s.name.value);
          walk(frags.get(s.name.value)!);
        },
      });
    walk(d);
    out.set(d.name.value, { kind: Kind.DOCUMENT, definitions: [d, ...used.map((n) => frags.get(n)!)] });
  }
  return out;
}

/** Each "<type>.<field>" doc selects, typed against schema (the desk's). */
export function fieldsOf(schema: GraphQLSchema, doc: DocumentNode): Set<string> {
  const ti = new TypeInfo(schema);
  const out = new Set<string>();
  visit(
    doc,
    visitWithTypeInfo(ti, {
      Field(n) {
        const p = ti.getParentType();
        if (p) out.add(`${p.name}.${n.name.value}`);
      },
    }),
  );
  return out;
}

/**
 * The op's own fields: from its root down while each selects one field
 * (dun, v1, updates). A host without one of them has no such op.
 */
export function ownPath(doc: DocumentNode): Set<FieldNode> {
  const op = doc.definitions.find((x) => x.kind === Kind.OPERATION_DEFINITION) as OperationDefinitionNode;
  const out = new Set<FieldNode>();
  let sel = op.selectionSet.selections;
  while (sel.length === 1 && sel[0].kind === Kind.FIELD) {
    out.add(sel[0]);
    sel = sel[0].selectionSet?.selections ?? [];
  }
  return out;
}

/**
 * doc without the fields named in optional, but for the op's own path
 * (ownPath), and without a field left with nothing selected; null when
 * nothing was dropped.
 */
export function stripped(schema: GraphQLSchema, doc: DocumentNode, optional: Record<string, string>): DocumentNode | null {
  const own = ownPath(doc);
  const ti = new TypeInfo(schema);
  let dropped = false;
  let d: DocumentNode = visit(
    doc,
    visitWithTypeInfo(ti, {
      Field(n) {
        const p = ti.getParentType();
        if (p && !own.has(n) && `${p.name}.${n.name.value}` in optional) {
          dropped = true;
          return null;
        }
      },
    }),
  );
  if (!dropped) return null;
  // A field whose every child went goes too; then its parent, if that was its last.
  for (let again = true; again; ) {
    again = false;
    d = visit(d, {
      Field: {
        leave(n) {
          if (n.selectionSet && n.selectionSet.selections.length === 0) {
            again = true;
            return null;
          }
        },
      },
    });
  }
  return d;
}

/** The op's document as the client sends it: printed, op then fragments. */
export const printed = (doc: DocumentNode) => doc.definitions.map((x) => print(x)).join("\n\n");

/** older.ts: each op that selects an OPTIONAL field off its own path, without them. */
export function olderFile(schema: GraphQLSchema, src: string, header: string): string {
  const lines: string[] = [];
  for (const [name, doc] of [...deskOps(src)].sort(([a], [b]) => a.localeCompare(b))) {
    const s = stripped(schema, doc, OPTIONAL);
    if (s) lines.push(`  ${name}: ${JSON.stringify(printed(s))},`);
  }
  return `${header}
/**
 * An op's document without the fields an older host lacks (gql/skew.ts
 * OPTIONAL), by op name: what gql sends when the host refuses the op's
 * own document for a field it does not know (client.ts).
 */
export const OLDER: Record<string, string> = {
${lines.join("\n")}
};
`;
}
