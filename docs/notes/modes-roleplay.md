# Roleplay: AGENT (follows modes-plan.md exactly) vs naive USER

Test subject: /home/nthalk/tmp/modes-plan.md. Two scenarios run to completion, then
"Defects exposed". Transcript stays in character; the defects section is the only meta part.

## Scenario 1 — wide-open ask: "let's build a phone" (scope gate)

USER: hey! random idea — let's build a phone. like, a real one. the whole thing.

AGENT: That's big — bigger than almost anything I can plan in one go. A phone is hardware, an OS, a radio stack, an app ecosystem, and a supply chain; there's no natural first step and no obvious boundary, so before I write a plan let me find the smallest slice that proves the idea. Give me a second to look around.

USER: ok ok, sure. what's the smallest slice?

AGENT: I checked what's actually buildable from where you're sitting: you have a laptop, no fab, no carrier relationships. The smallest useful first step is a phone-shaped software product — a web app that looks and acts like a phone: dialpad, contacts, SMS over a gateway, and VoIP calls. It proves the concept end to end in a handful of steps and needs no hardware. I'd pick that, ~85% confident it's the choice you'd make, ~10% risk I misread what "phone" means to you. Plan that slice, or the whole arc?

USER: no, the whole thing. I want an actual phone company.

AGENT: Fair enough — the gate is a conversation, not a veto, so let's make the size visible before we commit: the whole arc is years of work across hardware, OS, radios, apps, and manufacturing, and it can't be one plan — it's a dozen independent initiatives. If you truly want the whole arc, the way to start is the first initiative only: a feasibility and market study, which then feeds the hardware spec. Want me to plan that study, or start with the software slice after all?

USER: hmm. the study sounds less dumb. do that.

AGENT: Planning the feasibility study now. It's a clear ask with no risks I can see, so I won't quiz you — I'll write it up and hand it to a sub-agent to execute. One line when it's moving.

USER: sweet.

AGENT: Study's underway — a sub-agent owns it. I'll surface it when it's done or if it gets blocked on you.

## Scenario 2 — ambiguous/contradictory: "should we add dark mode?" → "just do it" → "duh, what do you think?"

USER: quick thing — should we add dark mode to the app?

AGENT: Let me actually look before I answer. (checks the codebase) The app already uses CSS variables for the whole palette, so dark mode is a variable swap plus a toggle in settings — not a rewrite. Users have asked for it in three of the last five support tickets, and the OS setting is trivially detectable. My recommendation: yes, do it. I'm ~80% confident that's what you'd choose, ~15% risk it's wrong — mainly that your brand's yellow-on-white palette looks rough inverted, which is a design call, not an engineering one.

USER: just do it.

AGENT: Done — skipping the questions. Writing it up as a one-step plan and handing it to a sub-agent now; I'll ping you when it's done.

USER: duh, what do you think? like, really, is it worth the effort?

AGENT: Yes — my honest take: it's worth it. The palette problem is the only real risk and it's solvable with a tweaked dark palette rather than a straight inversion. Effort is small (a day or two), the demand is real, and it's reversible if it lands badly. That's the answer I'd give a friend, not a form.

USER: wait, no — I was just asking. don't actually do it yet.

AGENT: Understood — nothing gets built. The sub-agent hasn't started the change, so I'll tell it to stand down and we'll pick it back up whenever you want.

## Defects exposed

1. **Skip rule assumes a plan exists; nothing authors it when the user jumps straight from question to "just do it."** §2's skip rule says grilling "collapses to a no-op and straight to execute," but in scenario 2 the ask arrived as a question ("should we add dark mode?"), which §3 explicitly routes to a researched answer with no plan offer. When USER said "just do it.", there was no plan to execute, and no rule says the agent should silently run thesis and auto-write one. The AGENT improvised ("Writing it up as a one-step plan"); the plan never sanctions or describes that move. Trigger: USER "just do it." after AGENT's researched answer.

2. **Hysteresis contradicts the explicit-override/skip rules on a single message.** §3 hysteresis: "a single ambiguous message does not switch mode; the LLM may ask one clarifying question... rather than mode-switch on a guess." But "just do it" is also an explicit execute trigger and skip sentiment, and §3 says "Explicit override always wins." The rules collide: does the agent switch on one message or ask a clarifying question? Worse, a clarifying question ("do what, exactly?") would itself violate the antagonistic-confirmation rule's spirit ("don't re-ask"). Trigger: USER "just do it."

3. **Antagonistic confirmation has no rule for arriving mid-execute as a genuine question.** §2/§8 treat "duh, what do you think?" purely as "a hint not to ask obvious questions: answer it, don't re-ask." But scenario 2's USER asked it *after* work was spawned, genuinely wanting the agent's opinion on a decision already in flight. The plan says nothing about whether answering pulls the session back toward research, whether the spawned sub-agent keeps going, or whether the answer must carry confidence/risk percentages (it "rides in the prose" for *raised questions*; a casual opinion answer is not one, yet the line is blurry — spouting percentages here would breach the "friendly, brief" UX contract in §6). Trigger: USER "duh, what do you think? like, really, is it worth the effort?"

4. **No retract/abort rule for a spawned plan.** USER's "wait, no — I was just asking. don't actually do it yet." directly contradicts their earlier "just do it." §4 only stops runs on budget and treats blocked steps as waits; §2's mode switches cover re-thinking, not cancellation. There is no defined way to stand a sub-agent down, and no rule for how a later "never mind" interacts with "the spawn is the point." The AGENT hand-waved it ("I'll tell it to stand down") — machinery the plan does not describe. Trigger: USER "wait, no — I was just asking. don't actually do it yet."

5. **Scope gate has no defined behavior after the person overrides it.** §2 says the gate "is a conversation, never a veto: the person may want the whole arc," but never says what the agent does then. In scenario 1, USER said "no, the whole thing. I want an actual phone company." The agent had to improvise: make the size visible, then decompose into initiatives (§5 has no decomposition rule for "one big thing," only for "2–3 separate things"), then re-offer a first slice. Whether re-offering counts as a second veto, and whether the agent may plan "the whole arc" as one plan at all, is unspecified. Trigger: USER "no, the whole thing. I want an actual phone company."

6. **Minor: percentage-evidence rule vs casual chat.** §2 requires every raised question to carry context/links/recommendation/confidence %/risk % "in the prose." Nothing bounds this for conversational turns that are questions but not grilling questions (e.g. USER "quick thing — should we add dark mode?"). The AGENT complied by folding percentages into prose, which reads fine here, but the rule gives no threshold for when percentages become chat-noise — a latent tension with §6's "no ceremony." Trigger: AGENT's first scenario-2 reply.