# Goal: follow a stream an ask starts in another directory

The person works from a common folder (`work`), whose AGENTS.md sends work
into subprojects and git worktrees. They ask for a fix in one repo; the
main agent starts the work in a subproject (`api/fix-login`, a worktree
on goal/fix-login). They want to find that stream from the ask, see it is
the ask's, go back up, and see what the ask has spent with it.

These scripts are walked by hand, not by bin/ux-desk trial. Today was
walked on dev at 0ae6ee5c, before phase a. Since phase a, today's walk is
ux/goals/stream-child.md on the streams fixture, a blind trial
(flow-stream-child-today); the proposed script is phase b's to d's
(docs/notes/stream-children.md); phase d's part is walked by
ux/goals/stream-delegated.md on streams-d (flow-stream-delegated-today).

## Script: today

    look
    type "fix the login bug in api"
    key Enter
    click "Spend"
    click "Plan & artifacts"
    click "fix-login"
    click "Fix the login bug in api"

## Script: proposed

    look
    type "fix the login bug in api"
    key Enter
    click "Plan & artifacts"
    click "Open fix-login"
    click "Fix the login bug in api"
    click "Spend"
