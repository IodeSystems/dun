---
question: Why does a test case whose spec is "the env var is absent" need an
explicit `os.Unsetenv`, not `t.Setenv(name, "")`?
source: st_1m875ax3wasmdwkyq547e9 (key via env, not argv) rework round 2, 2026-11-25
---

`t.Setenv(name, "")` makes the variable PRESENT with an empty value; code that
guards on presence — replacing an existing entry rather than appending one —
never takes its absent path, so a suite of all-`t.Setenv` sub-cases never
exercises the absent case. The discipline: a case whose spec is "var absent in the
environment" must explicitly un-set the var (`os.Unsetenv`, with cleanup), or
run against a clean env; empty means empty, not absent. Motivating case:
`internal/tui/cliflags_test.go`, `TestKeyOnTheDundEnv` — round-1 review found
`dundServeEnv` drops the passed key when `DUN_LLM_KEY` is absent, because the
original sub-cases never left the var absent in the test environment.
