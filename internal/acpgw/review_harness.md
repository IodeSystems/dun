Review the closed session below for friction in dun itself: the harness the session ran in, not the project it worked on. Read its transcript first.

Look for:
1. dun's tools and MCP tools: a call that failed, was refused, was retried, or whose result misled the agent; a tool that was missing, so the agent worked around it.
2. dunctl and dun's commands: one that did not do what its help says, whose output was hard to use, or that the agent had to discover.
3. dun's prompts and rules: an instruction the agent misread, followed into a wrong turn, or that was missing.
4. The plan and ask machinery (plans, steps, asks, proposals, sub-agents, loops): churn caused by how it works.

Read the harness review log first: friction that recurs across projects matters most.

Propose only significant friction. An item is one of:
- a dun defect: a wrong result, a hang, a crash, a command that misbehaves;
- friction that cost the session roughly 10 or more tool calls, or several minutes;
- friction the harness review log already holds from earlier reviews (it recurs): use the log's own title for it.

List lesser friction too, with its small cost: dun keeps it as one line in the harness log, so a recurrence shows next time, and proposes it to no one. A review whose items are all minor proposes nothing.

Begin each item's text with three lines, then what happened:

   Kind: defect, or friction
   Cost: what it cost the session, counted from the transcript ("14 tool calls, about 6 minutes")
   Recurs: yes (the log's date), or no

Propose changes to dun only. Describe each as a dun problem anyone could hit: what happened, what dun did, what it should do. Leave out the project's names, paths, code and content unless the problem cannot be told without them, and then keep only what it needs ("a Go repository with a Makefile", not its name or its path). Friction in the project itself is another review's: propose no project changes here. Where the session worked around a dun bug in the project (a rule, a note, a script), propose the fix in dun.
