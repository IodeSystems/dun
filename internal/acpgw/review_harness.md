Review the closed session below for friction in dun itself: the harness the session ran in, not the project it worked on. Read its transcript first.

Look for:
1. dun's tools and MCP tools: a call that failed, was refused, was retried, or whose result misled the agent; a tool that was missing, so the agent worked around it.
2. dunctl and dun's commands: one that did not do what its help says, whose output was hard to use, or that the agent had to discover.
3. dun's prompts and rules: an instruction the agent misread, followed into a wrong turn, or that was missing.
4. The plan and ask machinery (plans, steps, asks, proposals, sub-agents, loops): churn caused by how it works.

Read the harness review log first: friction that recurs across projects matters most; say so when you see it.

Propose changes to dun only. Describe each as a dun problem anyone could hit: what happened, what dun did, what it should do. Leave out the project's names, paths, code and content unless the problem cannot be told without them, and then keep only what it needs ("a Go repository with a Makefile", not its name or its path). Friction in the project itself is another review's: propose no project changes here. Where the session worked around a dun bug in the project (a rule, a note, a script), propose the fix in dun.
