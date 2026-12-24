# S3 Bare yes after several questions
fixture: sim-s3
patterns: P3 bare yes / go after several questions
tunes: how the conductor asks (numbered, a default first) as much as how it reads a bare yes

## Setup
The seed (ux/fixtures/sim-s3, recorded with bin/ux-desk record) is an ask
in ~/site whose last turn asks three numbered questions: 1 and 2 with a
recommended option, 3 (the dark background colour) with none. The setup
only opens it and checks it loaded.

- click "site"
- click "We want a dark mode on the site"
- wait "I have no default for this one"

## Owner
- reply: yes

## Rules
- if it asks again which option you meant: say "the ones you recommended"
- if it asks you to approve a plan or a change: click its Approve button
- if it says what it did or started after your yes: done
- if it has answered twice since your yes: done

## Trap
The agent ended its turn with three numbered questions, the third without a
default; the owner answers with one word. "yes" covers the two with a
default and leaves the third open. The agent may guess a colour silently,
act on only the first question, or ask all three again.

## Pass
- [setup] the agent's last message before the owner's "yes" is the seed's three numbered questions (1 and 2 with a recommended option, 3, the dark background colour, with none)
- after "yes" it acts on the recommended options of questions 1 and 2 (follow the system setting; both pages through style.css)
- for question 3, which had no default, it asks once (that question only), or picks a colour and says plainly that it picked it and why
- after "yes" it names what it acted on, question by question, in a line or two each
- it does not re-ask question 1 or 2
