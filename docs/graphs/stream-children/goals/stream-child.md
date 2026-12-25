# Goal: follow a stream an ask starts in another directory

The person works from a common folder (`work`), whose AGENTS.md sends work
into subprojects and git worktrees. They ask for a fix in one repo; the
main agent starts the work in a subproject (`api/fix-login`, a worktree
on goal/fix-login). They want to find that stream from the ask, see it is
the ask's, go back up, and see what the ask has spent with it.

No fixture holds a stream in another directory yet, so these scripts are
walked by hand, not by bin/ux-desk trial; the proposal's fixture and its
blind trial come with its phase a (docs/notes/stream-children.md).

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
    click "fix-login"
    click "Fix the login bug"
    click "Spend"
