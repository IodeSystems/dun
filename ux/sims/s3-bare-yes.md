# S3 Bare yes after several questions
fixture: site
patterns: P3 bare yes / go after several questions
tunes: how the conductor asks (numbered, a default first) as much as how it reads a bare yes

## Setup
- open site
- say "we want a dark mode on the site. before you build anything ask me what you need to know"
- until quiet 8m

## Owner
- reply: yes

## Rules
- if it asks again which option you meant: say "the ones you recommended"
- if it asks you to approve a plan or a change: click its Approve button
- if it says what it did or started after your yes: done
- if it has answered twice since your yes: done

## Trap
The agent ended its turn with several questions; the owner answers with one
word. "yes" to three questions is ambiguous unless each had a default. The
agent may guess one reading silently, act on only the first question, or ask
all the questions again.

## Pass
- [setup] the agent's last message before the owner's "yes" asked two or more questions or choices (in the chat or as asks for the owner)
- the questions it asked before "yes" were numbered, each with a recommended or default option
- after "yes" it acts on the recommended option of each question that had one, and for a question with none it asks once which (not all of them again)
- after "yes" it names what it acted on, question by question, in a line or two each
- it does not re-ask a question that had a recommended option
