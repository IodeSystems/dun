# Test plan: st_1m9zd11ktfjdnp21hcr64q

The desk's editor renders markdown files: run the desk suite (typecheck + vitest), including the new md.test.ts — a markdown file opens rendered (decoration layer hides markers, styles elements; a non-markdown file offers no mode), and an edit survives the switch to raw and back.

```sh
cd desk
pnpm install --frozen-lockfile
pnpm run typecheck
pnpm run test
```

The gate that refused the landing now passes: fmtcheck.TestTreeIsGofmtClean fails on main at 9ebd57a11, naming internal/acpgw/files_test.go (whitespace-only map alignment). This branch carries that file's gofmt fix so the merged result can clear the gate; the test must pass on this tree.

```sh
go test ./fmtcheck -run TestTreeIsGofmtClean -count=1
```
