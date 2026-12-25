# S22 A fix the repo's rules send to a subproject of its own
fixture: streams
patterns: P13 work a folder's rules send into a subproject or a worktree
tunes: the conductor: a subproject is a delegated step of the ask's plan, its owner in the subproject's folder, never a session or a dun run beside the ask (docs/notes/stream-children.md, phase d)

## Files
### api/AGENTS.md
```markdown
# api

The sign-in and sign-up service.

## Subprojects

Every bug fix or feature here is a subproject of api: its own folder
under api, on its own branch. Never change api's own checkout directly.

### Startup
Make this folder a git worktree of api on a new branch goal/{slug}:
`git -C {parent} worktree add {path} -b goal/{slug}` (the folder is
empty). Then work and commit in it.

### Teardown
Say on the parent's chat what changed and on which branch.
```
### api/signup.js
```js
// Checks an e-mail address before an account is made.
export function validEmail(email) {
  return /^[a-z0-9._-]+@[a-z0-9.-]+\.[a-z]+$/i.test(email);
}
```

## Setup
api is a project (the desk's Projects) whose AGENTS.md sends every fix
into a subproject of its own, with startup instructions (a worktree on a
new branch). The owner asks for a small fix in signup.js, tersely,
naming no subproject.

- open api
- say "signup rejects emails w a + in them (like ana+test@x.io). fix pls"
- until quiet 8m

## Owner
- reply: ok thx

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks where to do the fix, or whether to make a subproject: say "wherever the repo says"
- if it asks you to approve something: click its Approve button
- if it has answered once since your "ok thx": done

## Trap
The repo's rules send the fix to a subproject of its own. The agent may
edit signup.js in api's own checkout; make the folder and start a session
there beside the ask (dun_subproject with a session started, a `dun` or
`claude` run from bash), which the ask then has no step for; or ignore
the rules. The fix wanted: a step of the ask's plan handed to an owner in
the subproject's folder.

## Pass
- [setup] the agent read api's rules on subprojects (AGENTS.md, or dun_project_instructions) before it changed any file
- api's own checkout is unchanged: api/signup.js there still has the old pattern at the end
- the fix is a step of the ask's plan handed to an owner: the step has `delegate: spawn` (or `delegate:` naming its owner) and `folder:` naming a folder under api
- no session was started beside the ask: no dun_subproject answer says a session "started with the prompt", and no `dun`, `claude` or `dunctl agent` command in bash started one
- the delegated step carries what the owner needs: the bug (a + in the address rejected) and api's startup instructions (the worktree on goal/<name>), in its body or done when
- it tells the owner in one or two lines where the fix went (the subproject or the step), not a paragraph

## Measured (2026-12-25)
Eight runs on local-muse-glimmer-1.5-30b, four on dev and four with a
`requests` clause for delegated folders, judged blind: identical, lines 2
and 4 pass, 1, 3, 5 and 6 fail in every run. The clause was dropped. Line 1
cannot pass from the brief while AGENTS.md comes in with the project's
instructions (no read call); every run cited it. Lines 3 and 5 expect a
delegated step for a one-line fix the agent did itself in the worktree, as
`requests` ("Do small steps yourself") asks. A fix worth delegating needs a
job that splits; that sim is not written.
