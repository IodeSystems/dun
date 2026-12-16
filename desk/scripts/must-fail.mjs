// The negative type checks (typecheck-fail/README): each fixture's tsc
// must fail at every line its bad.ts marks "must fail: TSnnnn", with that
// error. A marked line that compiles is the failure here.
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const root = new URL("..", import.meta.url).pathname;
const dir = join(root, "typecheck-fail");
const tsc = join(root, "node_modules/.bin/tsc");
let bad = 0;
for (const name of readdirSync(dir, { withFileTypes: true }).filter((d) => d.isDirectory()).map((d) => d.name)) {
  const src = readFileSync(join(dir, name, "bad.ts"), "utf8").split("\n");
  const want = src.flatMap((l, i) => {
    const m = /must fail: (TS\d+)/.exec(l);
    return m ? [{ line: i + 1, code: m[1] }] : [];
  });
  const r = spawnSync(tsc, ["-p", join(dir, name)], { cwd: root, encoding: "utf8" });
  const out = r.stdout + r.stderr;
  const got = [...out.matchAll(/bad\.ts\((\d+),\d+\): error (TS\d+)/g)].map((m) => ({ line: +m[1], code: m[2] }));
  if (!want.length) {
    console.error(`typecheck-fail/${name}: bad.ts marks no line "must fail: TSnnnn"`);
    bad++;
    continue;
  }
  for (const w of want)
    if (!got.some((g) => g.line === w.line && g.code === w.code)) {
      console.error(`typecheck-fail/${name}/bad.ts:${w.line}: compiled without ${w.code}: the check it proves is gone`);
      bad++;
    }
  for (const g of got)
    if (!want.some((w) => w.line === g.line)) {
      console.error(`typecheck-fail/${name}/bad.ts:${g.line}: an unmarked ${g.code}: fix the fixture\n${out}`);
      bad++;
    }
  if (!bad) console.log(`typecheck-fail/${name}: fails as it must (${want.map((w) => `${w.code} at ${w.line}`).join(", ")})`);
}
process.exit(bad ? 1 : 0);
